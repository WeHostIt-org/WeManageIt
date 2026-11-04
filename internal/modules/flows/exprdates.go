package flows

import (
	_ "embed"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/dop251/goja"
)

// datetimeSource is DateTime and Duration for graph expressions.
//
//go:embed datetime.js
var datetimeSource string

var datetimeProg = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("datetime.js", datetimeSource, false)
})

// installDates defines DateTime, Duration, $now and $today in vm, with zone
// (a name exprZone knows; UTC when empty) the default zone.
func installDates(vm *goja.Runtime, zone string) error {
	if zone == "" {
		zone = "UTC"
	}
	if exprZone(zone) == nil {
		return errors.New("the Flow's time zone " + strconv.Quote(zone) + " is unknown")
	}
	prog, err := datetimeProg()
	if err != nil {
		return err
	}
	lib, err := vm.RunProgram(prog)
	if err != nil {
		return err
	}
	install, _ := goja.AssertFunction(lib)
	offset := func(call goja.FunctionCall) goja.Value {
		loc := exprZone(call.Argument(0).String())
		if loc == nil {
			return goja.Null()
		}
		ms := call.Argument(1).ToFloat()
		_, secs := time.UnixMilli(int64(ms)).In(loc).Zone()
		return vm.ToValue(secs / 60)
	}
	now := time.Now().UnixMilli()
	_, err = install(goja.Undefined(), vm.GlobalObject(), vm.ToValue(offset), vm.ToValue(zone), vm.ToValue(now))
	return err
}

var (
	fixedZoneName = regexp.MustCompile(`^(?i:UTC|GMT)([+-])(\d{1,2})(?::?(\d{2}))?$`)
	zones         sync.Map // name → *time.Location, for names that load
)

// exprZone finds a time zone by IANA name ("Europe/London"), UTC, or a
// fixed offset ("UTC+2", "UTC-05:30"); nil when there is none. The
// server's own zone is never used.
func exprZone(name string) *time.Location {
	switch strings.ToUpper(name) {
	case "UTC", "Z", "GMT", "ETC/UTC":
		return time.UTC
	case "", "LOCAL":
		return nil
	}
	if m := fixedZoneName.FindStringSubmatch(name); m != nil {
		h, _ := strconv.Atoi(m[2])
		min, _ := strconv.Atoi(m[3])
		if h > 18 || min > 59 {
			return nil
		}
		secs := (h*60 + min) * 60
		if m[1] == "-" {
			secs = -secs
		}
		return time.FixedZone(name, secs)
	}
	if len(name) > 64 {
		return nil
	}
	if loc, ok := zones.Load(name); ok {
		return loc.(*time.Location)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	zones.Store(name, loc)
	return loc
}
