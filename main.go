// sftorch: flashlight extras for Sailfish OS on the Jolla Phone (2026).
//
//   - Double press of the power key toggles the flashlight (screen on or
//     off). After a power-key switch-on, one press turns it off again.
//   - Torch brightness, 1-100 % of the stock brightness (150 mA, which is
//     what the flash driver programs on every switch-on), through the flash
//     chip's V4L2 "Intensity, Torch Mode" control. The driver overwrites the
//     chip's torch current behind that control whenever the light is
//     switched on, so the setting is written again right after a switch-on
//     and checked against the chip's registers. Changes apply live.
//   - The kernel's strict low-battery cut-off is turned off; this service
//     turns the light off at 3 % battery instead (unless charging).
//
// The power key is configured in mce (actions_double_on/off -> dbus2, which
// mce reports as com.nokia.mce.signal.power_button_trigger("event2")); the
// original mce values are saved and put back when the service stops, and
// "sftorch restore" puts them back after a service that did not stop cleanly.
// The flashlight itself is switched through the stock provider
// (org.sailfish.flashlight.provider on the user's session bus), so the top
// menu toggle stays in sync. The app talks to org.sftorch on the session bus.
// Runs as root.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/godbus/dbus/v5"
)

const (
	provName  = "org.sailfish.flashlight.provider"
	provPath  = "/org/sailfish/flashlight/provider"
	provIface = "org.sailfish.flashlight.provider"
	svcName   = "org.sftorch"
	svcPath   = "/org/sftorch"

	stateDir     = "/var/lib/sftorch"
	settingsFile = stateDir + "/settings.json"
	mceOrigFile  = stateDir + "/mce-orig.json"
	ptFile       = "/sys/class/flashlight_core/flashlight/flashlight_pt"
	ptSaveFile   = "/run/sftorch-pt-strict" // the driver's own strict flag, until the next boot
	batteryDir   = "/sys/class/power_supply/battery"

	minBattery = 3 // percent; the light goes off at or below this

	mceKey     = "/system/osso/dsm/powerkey/"
	actToggle  = "dbus2"
	actOff     = "dbus3"
	sigToggle  = "event2"
	sigOff     = "event3"
	cidTorchMA = 0x9c0908 // V4L2_CID_FLASH_TORCH_INTENSITY

	// The flash driver (aw36515.ko, FLASH_IOC_SET_ONOFF) writes this torch
	// current into the chip on every switch-on; it is the stock brightness
	// and this service's 100 %. The chip itself goes up to 500 mA.
	stockTorchUA = 150000

	chipName   = "aw36515" // regmap name of the flash chip
	regmapGlob = "/sys/kernel/debug/regmap/*/name"
	regTorch1  = 0x05 // torch current code, LED 1 (the one the stock light uses)
	regTorch2  = 0x06 // torch current code, LED 2

	holdTime = 2 * time.Second // how long a switch-on is watched for the driver's overwrite
)

var powerKeys = []string{"actions_double_on", "actions_double_off", "actions_single_on", "actions_single_off"}

// mce's built-in power key actions: what a key goes back to when it was left
// on one of ours and the saved original is gone.
var mceDefaults = map[string]string{
	"actions_double_on":  "blank,tklock,devlock,vibrate",
	"actions_double_off": "unblank,tkunlock",
	"actions_single_on":  "blank,tklock",
	"actions_single_off": "unblank",
}

// sessionAddr returns the address of the user's session bus: the first
// user's (uid 100000 on Sailfish), or else that of the user who is logged in.
func sessionAddr() string {
	const sock = "/dbus/user_bus_socket"
	p := "/run/user/100000" + sock
	if _, err := os.Stat(p); err != nil {
		if m, _ := filepath.Glob("/run/user/[1-9]*" + sock); len(m) > 0 {
			p = m[0]
		}
	}
	return "unix:path=" + p
}

type settings struct {
	Brightness int `json:"brightness"`
}

type service struct {
	mu         sync.Mutex
	sys        *dbus.Conn
	sess       *dbus.Conn
	cfg        settings
	on         bool
	orig       map[string]string // mce power key values before we changed them
	singleHook bool              // single press currently means "light off"
	holdGen    int               // bumped to stop an older holdBrightness loop
}

// ---------- files ----------

func readJSON(path string, v interface{}) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v interface{}) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readInt(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

// batteryLow reports whether the battery is at or below minBattery and not
// charging. Unreadable values count as "not low".
func batteryLow() (bool, int) {
	c, err := readInt(filepath.Join(batteryDir, "capacity"))
	if err != nil {
		return false, -1
	}
	st, _ := os.ReadFile(filepath.Join(batteryDir, "status"))
	s := strings.TrimSpace(string(st))
	charging := s == "Charging" || s == "Full"
	return c <= minBattery && !charging, c
}

// ptRead returns the flash driver's power-throttling state,
// "<low_vol> <low_bat> <over_cur> <strict>" (the last line of the file; a
// line of column names comes first).
func ptRead() ([4]int, error) {
	var v [4]int
	b, err := os.ReadFile(ptFile)
	if err != nil {
		return v, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(f) != 4 {
		return v, fmt.Errorf("unexpected content %q", lines[len(lines)-1])
	}
	for i := range v {
		if v[i], err = strconv.Atoi(f[i]); err != nil {
			return v, err
		}
	}
	return v, nil
}

func ptWrite(v [4]int) error {
	return os.WriteFile(ptFile, []byte(fmt.Sprintf("%d %d %d %d\n", v[0], v[1], v[2], v[3])), 0)
}

// ptRelax turns off the flash driver's strict power-throttling mode: on a
// low-battery event the driver then lowers the current instead of refusing
// to light. Only the strict flag is changed; the driver's low-voltage,
// low-battery and over-current levels are written back as read. The flag's
// own value is kept in ptSaveFile and put back by ptRestore.
func ptRelax() {
	v, err := ptRead()
	if err != nil {
		log.Printf("power throttling: %v", err)
		return
	}
	if v[3] == 0 {
		return // not strict, or relaxed by an earlier run
	}
	if err := os.WriteFile(ptSaveFile, []byte(strconv.Itoa(v[3])+"\n"), 0600); err != nil {
		log.Printf("power throttling: %v", err)
		return
	}
	v[3] = 0
	if err := ptWrite(v); err != nil {
		log.Printf("power throttling: %v", err)
		os.Remove(ptSaveFile)
		return
	}
	log.Printf("power throttling: strict mode off")
}

// ptRestore puts the driver's own strict flag back (service stop, removal).
func ptRestore() {
	strict, err := readInt(ptSaveFile)
	if err != nil {
		return // never relaxed in this boot
	}
	v, err := ptRead()
	if err == nil {
		v[3] = strict
		err = ptWrite(v)
	}
	if err != nil {
		log.Printf("power throttling: %v", err)
		return
	}
	os.Remove(ptSaveFile)
	log.Printf("power throttling: strict mode back to %d", strict)
}

// ---------- torch brightness (V4L2 subdevices of the flash chip) ----------

type v4l2Queryctrl struct {
	ID, Type                uint32
	Name                    [32]byte
	Min, Max, Step, Default int32
	Flags                   uint32
	Reserved                [2]uint32
}

type v4l2Control struct {
	ID    uint32
	Value int32
}

func vidiocIOWR(nr, size uintptr) uintptr { return 3<<30 | size<<16 | uintptr('V')<<8 | nr }

func ioctl(fd uintptr, cmd uintptr, p unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, cmd, uintptr(p)); e != 0 {
		return e
	}
	return nil
}

// torchDevices lists the V4L2 subdevices of the flash chip (one per LED,
// named "aw36515-led0", ...) that have a torch intensity control. Another
// chip's subdevices are never written to.
func torchDevices() []string {
	var out []string
	names, _ := filepath.Glob("/sys/class/video4linux/v4l-subdev*")
	for _, n := range names {
		if b, err := os.ReadFile(filepath.Join(n, "name")); err != nil || !strings.HasPrefix(strings.TrimSpace(string(b)), chipName) {
			continue
		}
		dev := "/dev/" + filepath.Base(n)
		f, err := os.OpenFile(dev, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		q := v4l2Queryctrl{ID: cidTorchMA}
		if ioctl(f.Fd(), vidiocIOWR(36, unsafe.Sizeof(q)), unsafe.Pointer(&q)) == nil {
			out = append(out, dev)
		}
		f.Close()
	}
	return out
}

// torchValue maps pct (1-100) to a control value between the control's
// minimum and the stock current. The curve is quadratic, so equal slider
// steps look like roughly equal brightness steps.
func torchValue(q *v4l2Queryctrl, pct int) (val, step int32) {
	step = q.Step
	if step < 1 {
		step = 1
	}
	top := int32(stockTorchUA)
	if top > q.Max {
		top = q.Max
	}
	n := int64(top-q.Min) / int64(step) // highest code this service uses
	if n < 1 {
		return q.Min, step
	}
	if pct < 1 {
		pct = 1
	}
	code := (n*int64(pct)*int64(pct) + 5000) / 10000
	if pct >= 100 || code > n {
		code = n
	}
	return q.Min + int32(code)*step, step
}

// setBrightness sets every LED's torch current for pct and returns the
// register code the chip should then hold. The V4L2 control framework drops
// a write that equals its cached value, so with force the control is first
// set one step off; that makes the driver write the chip again.
func setBrightness(pct int, force bool) (int, error) {
	devs := torchDevices()
	if len(devs) == 0 {
		return -1, errors.New("no torch devices")
	}
	code := -1
	var firstErr error
	for _, dev := range devs {
		f, err := os.OpenFile(dev, os.O_RDWR, 0)
		if err != nil {
			firstErr = err
			continue
		}
		q := v4l2Queryctrl{ID: cidTorchMA}
		err = ioctl(f.Fd(), vidiocIOWR(36, unsafe.Sizeof(q)), unsafe.Pointer(&q))
		if err == nil {
			v, step := torchValue(&q, pct)
			if force {
				alt := v - step
				if alt < q.Min {
					alt = v + step
				}
				c := v4l2Control{ID: cidTorchMA, Value: alt}
				_ = ioctl(f.Fd(), vidiocIOWR(28, unsafe.Sizeof(c)), unsafe.Pointer(&c))
			}
			c := v4l2Control{ID: cidTorchMA, Value: v}
			err = ioctl(f.Fd(), vidiocIOWR(28, unsafe.Sizeof(c)), unsafe.Pointer(&c))
			if err == nil {
				code = int((v - q.Min) / step)
			}
		}
		f.Close()
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", dev, err)
		}
	}
	return code, firstErr
}

var (
	torchMu      sync.Mutex // serializes brightness writes
	chipRegsPath string     // debugfs register dump of the flash chip, "-" if there is none
)

// chipReg reads one register of the flash chip through the regmap debugfs
// file (read-only; each line is "rr: vv\n", so only that register is read).
func chipReg(reg int) (int, bool) {
	if chipRegsPath == "" {
		chipRegsPath = "-"
		names, _ := filepath.Glob(regmapGlob)
		for _, n := range names {
			if b, err := os.ReadFile(n); err == nil && strings.TrimSpace(string(b)) == chipName {
				chipRegsPath = filepath.Join(filepath.Dir(n), "registers")
				break
			}
		}
	}
	if chipRegsPath == "-" {
		return 0, false
	}
	f, err := os.Open(chipRegsPath)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	buf := make([]byte, 7)
	if n, _ := f.ReadAt(buf, int64(reg)*7); n < 6 {
		return 0, false
	}
	if string(buf[:4]) != fmt.Sprintf("%02x: ", reg) {
		return 0, false
	}
	v, err := strconv.ParseUint(string(buf[4:6]), 16, 8)
	if err != nil {
		return 0, false
	}
	return int(v), true
}

// chipHolds reports whether both torch registers hold code; ok is false
// when the chip cannot be read.
func chipHolds(code int) (same, ok bool) {
	a, ok1 := chipReg(regTorch1)
	b, ok2 := chipReg(regTorch2)
	if !ok1 || !ok2 {
		return false, false
	}
	return a == code && b == code, true
}

// applyBrightness sets the torch current for pct and makes sure the chip
// really holds it: when the chip differs from the control (the driver
// rewrote it on a switch-on) or cannot be read, the write is forced.
// verified is true when the chip was read back with the wanted value.
func applyBrightness(pct int) (verified bool, err error) {
	torchMu.Lock()
	defer torchMu.Unlock()
	code, err := setBrightness(pct, false)
	if err != nil {
		return false, err
	}
	if same, ok := chipHolds(code); ok && same {
		return true, nil
	}
	if _, err = setBrightness(pct, true); err != nil {
		return false, err
	}
	same, ok := chipHolds(code)
	return ok && same, nil
}

// holdBrightness keeps the wanted brightness on the chip for a short while
// after a switch-on: the driver programs the stock current when the light
// goes on, a moment before or after the provider reports it. It stops
// after holdTime so a later thermal limit set by the kernel is left alone.
func (s *service) holdBrightness() {
	s.mu.Lock()
	s.holdGen++
	gen := s.holdGen
	s.mu.Unlock()
	go func() {
		end := time.Now().Add(holdTime)
		for time.Now().Before(end) {
			s.mu.Lock()
			cur, pct := s.holdGen, s.cfg.Brightness
			s.mu.Unlock()
			if cur != gen {
				return
			}
			verified, err := applyBrightness(pct)
			if err != nil {
				log.Printf("brightness: %v", err)
				return
			}
			if verified {
				time.Sleep(20 * time.Millisecond)
			} else {
				time.Sleep(300 * time.Millisecond)
			}
		}
	}()
}

// holdStop ends a running holdBrightness loop (s.mu held).
func (s *service) holdStop() { s.holdGen++ }

// ---------- mce power key ----------

func (s *service) mceGet(key string) (string, error) {
	var v dbus.Variant
	err := s.sys.Object("com.nokia.mce", "/com/nokia/mce/request").
		Call("com.nokia.mce.request.get_config", 0, mceKey+key).Store(&v)
	if err != nil {
		return "", err
	}
	str, ok := v.Value().(string)
	if !ok {
		return "", fmt.Errorf("%s: not a string", key)
	}
	return str, nil
}

func (s *service) mceSet(key, val string) error {
	var ok bool
	err := s.sys.Object("com.nokia.mce", "/com/nokia/mce/request").
		Call("com.nokia.mce.request.set_config", 0, mceKey+key, dbus.MakeVariant(val)).Store(&ok)
	if err == nil && !ok {
		err = fmt.Errorf("mce refused %s=%s", key, val)
	}
	return err
}

// ours reports whether an mce value is one this service sets.
func ours(v string) bool { return v == actToggle || v == actOff }

// loadOriginals reads the saved original power key actions, or saves the
// current ones on the first run. A value that is already ours (left over
// from a crash) is never saved as an original: mce's default stands in.
func (s *service) loadOriginals() error {
	saved := map[string]string{}
	_ = readJSON(mceOrigFile, &saved)
	changed := false
	for _, k := range powerKeys {
		if v, ok := saved[k]; ok && !ours(v) {
			continue
		}
		cur, err := s.mceGet(k)
		if err != nil {
			return err
		}
		if ours(cur) {
			cur = mceDefaults[k]
			log.Printf("power key: %s was left on ours and no original is saved; using mce's default %q", k, cur)
		}
		saved[k] = cur
		changed = true
	}
	s.orig = saved
	if changed {
		return writeJSON(mceOrigFile, saved)
	}
	return nil
}

func (s *service) hookDouble() {
	for _, k := range []string{"actions_double_on", "actions_double_off"} {
		if err := s.mceSet(k, actToggle); err != nil {
			log.Printf("power key: %v", err)
		}
	}
}

// hookSingle makes one power key press turn the light off (s.mu held).
func (s *service) hookSingle(on bool) {
	if s.singleHook == on {
		return
	}
	for _, k := range []string{"actions_single_on", "actions_single_off"} {
		v := actOff
		if !on {
			v = s.orig[k]
		}
		if err := s.mceSet(k, v); err != nil {
			log.Printf("power key: %v", err)
		}
	}
	s.singleHook = on
}

// unhookLeftover puts back every power key action that is still one of ours:
// all of them (restore, before removal), or only the single press, which a
// run that crashed while the light was on leaves as "light off". Returns
// false if a key could not be read or set.
func (s *service) unhookLeftover(keys []string) bool {
	good := true
	for _, k := range keys {
		cur, err := s.mceGet(k)
		if err == nil && ours(cur) {
			v, ok := s.orig[k]
			if !ok || ours(v) {
				v = mceDefaults[k]
			}
			if err = s.mceSet(k, v); err == nil {
				log.Printf("power key: %s put back to %q", k, v)
			}
		}
		if err != nil {
			log.Printf("power key: %v", err)
			good = false
		}
	}
	return good
}

func (s *service) restorePowerKey() {
	for _, k := range powerKeys {
		if v, ok := s.orig[k]; ok {
			if err := s.mceSet(k, v); err != nil {
				log.Printf("restore %s: %v", k, err)
			}
		}
	}
	s.singleHook = false
}

// ---------- flashlight provider ----------

// session returns the session bus connection, nil while there is none.
func (s *service) session() *dbus.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sess
}

func (s *service) provOn() (bool, error) {
	c := s.session()
	if c == nil {
		return false, errors.New("no session bus")
	}
	v, err := c.Object(provName, provPath).GetProperty(provIface + ".flashlightOn")
	if err != nil {
		return false, err
	}
	on, _ := v.Value().(bool)
	return on, nil
}

func (s *service) provToggle() error {
	c := s.session()
	if c == nil {
		return errors.New("no session bus")
	}
	return c.Object(provName, provPath).Call(provIface+".toggleFlashlight", 0).Err
}

// setOn switches the light to the wanted state. fromKey marks a power-key
// switch-on, after which a single press turns the light off.
func (s *service) setOn(want, fromKey bool) error {
	if want {
		if low, c := batteryLow(); low {
			return fmt.Errorf("battery %d%%: flashlight stays off", c)
		}
		_, _ = applyBrightness(s.brightness())
	}
	cur, err := s.provOn()
	if err != nil {
		return err
	}
	if cur != want {
		if err := s.provToggle(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.on = want
	s.hookSingle(want && fromKey)
	if !want {
		s.holdStop()
	}
	s.mu.Unlock()
	if want {
		s.holdBrightness()
	}
	return nil
}

func (s *service) brightness() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Brightness
}

// stateChanged follows the light when it is switched elsewhere (top menu).
func (s *service) stateChanged(on bool) {
	if on {
		s.holdBrightness()
		if low, c := batteryLow(); low {
			log.Printf("battery %d%%: turning the flashlight off", c)
			_ = s.setOn(false, false)
			return
		}
	}
	s.mu.Lock()
	s.on = on
	if !on {
		s.hookSingle(false)
		s.holdStop()
	}
	s.mu.Unlock()
}

// ---------- D-Bus API for the app (session bus) ----------

type api struct{ s *service }

// State returns {"on":bool,"brightness":int,"battery":int,"min":int} as JSON.
func (a api) State() (string, *dbus.Error) {
	on, _ := a.s.provOn()
	_, c := batteryLow()
	b, _ := json.Marshal(map[string]interface{}{
		"on": on, "brightness": a.s.brightness(), "battery": c, "min": minBattery,
	})
	return string(b), nil
}

func (a api) SetBrightness(pct int32) *dbus.Error {
	if pct < 1 {
		pct = 1
	}
	if pct > 100 {
		pct = 100
	}
	a.s.mu.Lock()
	a.s.cfg.Brightness = int(pct)
	cfg := a.s.cfg
	a.s.mu.Unlock()
	if _, err := applyBrightness(int(pct)); err != nil {
		log.Printf("brightness: %v", err)
	}
	if err := writeJSON(settingsFile, cfg); err != nil {
		return dbus.MakeFailedError(err)
	}
	return nil
}

func (a api) Toggle() (bool, *dbus.Error) {
	on, err := a.s.provOn()
	if err != nil {
		return false, dbus.MakeFailedError(err)
	}
	if err := a.s.setOn(!on, false); err != nil {
		return on, dbus.MakeFailedError(err)
	}
	return !on, nil
}

// ---------- bus loops ----------

func (s *service) connectSession() error {
	c, err := dbus.Connect(sessionAddr())
	if err != nil {
		return err
	}
	if err := c.Export(api{s}, svcPath, svcName); err != nil {
		c.Close()
		return err
	}
	if r, err := c.RequestName(svcName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		log.Printf("session bus: could not own %s (%v, %v); app control disabled", svcName, r, err)
	}
	if err := c.AddMatchSignal(dbus.WithMatchInterface(provIface)); err != nil {
		c.Close()
		return err
	}
	if err := c.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchObjectPath(provPath)); err != nil {
		c.Close()
		return err
	}
	s.mu.Lock()
	s.sess = c
	s.mu.Unlock()
	if on, err := s.provOn(); err == nil {
		s.stateChanged(on)
	}
	ch := make(chan *dbus.Signal, 16)
	c.Signal(ch)
	go func() {
		for sig := range ch {
			if sig.Path != provPath {
				continue
			}
			if on, err := s.provOn(); err == nil {
				s.mu.Lock()
				changed := on != s.on
				s.mu.Unlock()
				if changed {
					s.stateChanged(on)
				}
			}
		}
		log.Printf("session bus closed")
		s.mu.Lock()
		if s.sess == c {
			s.sess = nil
		}
		s.mu.Unlock()
	}()
	log.Printf("session bus connected")
	return nil
}

func (s *service) watchPowerKey() error {
	// only from mce itself: any other program on the system bus could send
	// a signal of this name
	if err := s.sys.AddMatchSignal(dbus.WithMatchSender("com.nokia.mce"),
		dbus.WithMatchInterface("com.nokia.mce.signal"),
		dbus.WithMatchMember("power_button_trigger")); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 16)
	s.sys.Signal(ch)
	go func() {
		for sig := range ch {
			if sig.Name != "com.nokia.mce.signal.power_button_trigger" || len(sig.Body) == 0 {
				continue
			}
			arg, _ := sig.Body[0].(string)
			switch arg {
			case sigToggle:
				on, err := s.provOn()
				if err == nil {
					err = s.setOn(!on, true)
				}
				if err != nil {
					log.Printf("power key toggle: %v", err)
				}
			case sigOff:
				if err := s.setOn(false, false); err != nil {
					log.Printf("power key off: %v", err)
				}
			}
		}
	}()
	return nil
}

// restoreMain is "sftorch restore": puts back whatever a service that is no
// longer running left behind, the power key actions and the flash driver's
// strict flag. The package runs it before removal, after stopping the
// service. Exit status 0 means no power key action is ours any more.
func restoreMain() int {
	done := make(chan int, 1)
	go func() {
		s := &service{orig: map[string]string{}}
		var err error
		if s.sys, err = dbus.ConnectSystemBus(); err != nil {
			log.Printf("system bus: %v", err)
			done <- 1
			return
		}
		_ = readJSON(mceOrigFile, &s.orig)
		rc := 0
		if !s.unhookLeftover(powerKeys) {
			rc = 1
		}
		ptRestore()
		done <- rc
	}()
	select {
	case rc := <-done:
		return rc
	case <-time.After(20 * time.Second):
		log.Printf("restore: mce does not answer")
		return 1
	}
}

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		os.Exit(restoreMain())
	}
	if len(os.Args) > 1 && os.Args[1] == "brightness" && len(os.Args) > 2 {
		// Test helper: set the brightness once and show what the chip holds.
		p, _ := strconv.Atoi(os.Args[2])
		verified, err := applyBrightness(p)
		r1, _ := chipReg(regTorch1)
		r2, _ := chipReg(regTorch2)
		fmt.Printf("pct=%d verified=%v err=%v chip 05=%02x 06=%02x\n", p, verified, err, r1, r2)
		return
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		log.Fatal(err)
	}
	s := &service{cfg: settings{Brightness: 100}}
	_ = readJSON(settingsFile, &s.cfg)
	if s.cfg.Brightness < 1 || s.cfg.Brightness > 100 {
		s.cfg.Brightness = 100
	}

	ptRelax()
	if verified, err := applyBrightness(s.cfg.Brightness); err != nil {
		log.Printf("brightness: %v", err)
	} else if !verified {
		log.Printf("brightness: the flash chip's registers cannot be read back; writing blind")
	}

	var err error
	s.sys, err = dbus.ConnectSystemBus()
	if err != nil {
		log.Fatalf("system bus: %v", err)
	}
	if err := s.loadOriginals(); err != nil {
		log.Fatalf("power key originals: %v", err)
	}
	s.unhookLeftover([]string{"actions_single_on", "actions_single_off"})
	if err := s.watchPowerKey(); err != nil {
		log.Fatalf("power key: %v", err)
	}
	s.hookDouble()
	log.Printf("sftorch: brightness %d%%, power key double press toggles the flashlight", s.cfg.Brightness)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)

	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		s.mu.Lock()
		noSession := s.sess == nil
		s.mu.Unlock()
		if noSession {
			if err := s.connectSession(); err != nil {
				log.Printf("session bus: %v (retrying)", err)
			}
		}
		select {
		case <-stop:
			s.mu.Lock()
			s.restorePowerKey()
			s.mu.Unlock()
			ptRestore()
			log.Printf("sftorch: stopped, power key restored")
			return
		case <-tick.C:
			s.mu.Lock()
			on := s.on
			s.mu.Unlock()
			if on {
				if low, c := batteryLow(); low {
					log.Printf("battery %d%%: turning the flashlight off", c)
					_ = s.setOn(false, false)
				}
			}
		}
	}
}
