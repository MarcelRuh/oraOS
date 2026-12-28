package files

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type USBWarning struct {
	Target string `json:"target"`
	Slow   bool   `json:"slow"`
	Errors uint64 `json:"errors"`
}

type usbSample struct {
	dev, target           string
	sectors, busy, errors uint64
	known                 bool
}

func usbAttr(dir, key string) string {
	data, _ := os.ReadFile(filepath.Join(dir, key))
	return strings.TrimSpace(string(data))
}
func sampleUSB(dev, target string) usbSample {
	s := usbSample{dev: dev, target: target}
	f := strings.Fields(usbAttr(dev, "stat"))
	if len(f) >= 11 {
		s.sectors = number(f[2]) + number(f[6])
		s.busy = number(f[9])
	}
	var err error
	s.errors, err = strconv.ParseUint(usbAttr(dev, "device/ioerr_cnt"), 0, 64)
	s.known = err == nil
	return s
}
func (s usbSample) warning(now usbSample) USBWarning {
	w := USBWarning{Target: s.target}
	if s.known && now.known && now.errors > s.errors {
		w.Errors = now.errors - s.errors
	}
	// Count device busy time, excluding pauses and software rate limiting.
	if s.busy > 0 && now.busy > s.busy && now.sectors > s.sectors {
		n, ms := now.sectors-s.sectors, now.busy-s.busy
		w.Slow = ms >= 10000 && n >= 128*1024 && float64(n)*500/float64(ms) < 5*1024
	}
	return w
}

// Require one USB mass-storage interface, one disk and no stacked
// devices. Keep an open sysfs descriptor across unmount, never reopen
// power/control by a possibly recycled kernel device name.
func powerControl(dev, usb string) *os.File {
	if usbAttr(usb, "bNumInterfaces") != "1" {
		return nil
	}
	delay, err := strconv.Atoi(usbAttr(usb, "power/autosuspend_delay_ms"))
	if err != nil || delay < 0 {
		return nil
	}
	disks, err := filepath.Glob("/sys/block/*")
	if err != nil {
		return nil
	}
	found := false
	for _, d := range disks {
		resolved, e := filepath.EvalSymlinks(d)
		if e != nil {
			return nil
		}
		if strings.HasPrefix(resolved, usb+"/") {
			if resolved != dev {
				return nil
			}
			found = true
		}
	}
	if !found {
		return nil
	}
	f, _ := os.OpenFile(filepath.Join(usb, "power/control"), os.O_WRONLY, 0)
	return f
}
func (x *syncRun) watchUSB() func() {
	var samples []usbSample
	for i, r := range x.roots[1:] {
		if !r.external || r.network {
			continue
		}
		disks := backingDisks(devOf(r.dir))
		if len(disks) != 2 {
			continue
		}
		for dev := range disks {
			if !strings.HasPrefix(dev, "/sys/devices/") {
				continue
			}
			for p := dev; strings.HasPrefix(p, "/sys/devices/"); p = filepath.Dir(p) {
				if usbAttr(p, "bInterfaceClass") != "08" {
					continue
				}
				usb := filepath.Dir(p)
				if usbAttr(usb, "busnum") == "" {
					break
				}
				samples = append(samples, sampleUSB(dev, x.plan.Targets[i]))
				if x.ejectMount != 0 && x.plan.PowerSave && i == 0 {
					x.power = powerControl(dev, usb)
				}
				break
			}
		}
	}
	return func() {
		var warnings []USBWarning
		for _, s := range samples {
			w := s.warning(sampleUSB(s.dev, s.target))
			if w.Slow || w.Errors > 0 {
				warnings = append(warnings, w)
			}
		}
		x.jobs.mu.Lock()
		x.jobs.status.USBWarnings = warnings
		x.jobs.mu.Unlock()
	}
}
