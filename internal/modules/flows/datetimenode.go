package flows

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// The Date & Time node runs on the same DateTime library as expressions
// (datetime.js), so a date the node formats reads the same as one an
// expression formats.

func init() { registerNode(dateTimeNode{}) }

type dateTimeNode struct{}

var (
	dateOperations = []string{"now", "add", "subtract", "format", "extract", "difference", "round", "timezone"}
	dateUnits      = []string{"years", "quarters", "months", "weeks", "days", "hours", "minutes", "seconds", "milliseconds"}
	dateParts      = []string{"year", "quarter", "month", "weekNumber", "day", "weekday", "ordinal", "hour", "minute", "second", "millisecond"}
	dateFormats    = []string{"iso", "date", "time", "sql", "rfc2822", "http", "millis", "seconds", "relative", "custom"}
	dateDefaults   = map[string]string{"now": "currentDate", "add": "newDate", "subtract": "newDate", "format": "formattedDate",
		"extract": "datePart", "difference": "timeDifference", "round": "roundedDate", "timezone": "convertedDate"}
)

func (dateTimeNode) Spec() NodeSpec {
	date := func(ops ...string) ParamSpec {
		return ParamSpec{Name: "date", Label: "Date", Type: "string", Required: true, ShowWhen: show("operation", ops),
			Description: "An ISO 8601 date, Unix milliseconds or a DateTime, such as {{ $json.createdAt }}."}
	}
	return NodeSpec{Type: "core.dateTime", Version: 1, Title: "Date & Time", Group: "data", Mode: "once", Icon: "calendar-clock", Docs: "flow-nodes/date-time.md",
		Description: "Gets the current date, adds or subtracts time, formats dates, extracts parts, works out differences, rounds and changes time zones.",
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: dateOperations, Default: "format", Required: true},
			{Name: "includeTime", Label: "Include the time", Type: "boolean", Default: true, ShowWhen: show("operation", "now")},
			date("add", "subtract", "format", "extract", "round", "timezone"),
			{Name: "startDate", Label: "Start date", Type: "string", ShowWhen: show("operation", "difference")},
			{Name: "endDate", Label: "End date", Type: "string", ShowWhen: show("operation", "difference")},
			{Name: "amount", Label: "Amount", Type: "number", Default: 1, ShowWhen: show("operation", []string{"add", "subtract"})},
			{Name: "unit", Label: "Unit", Type: "options", Options: dateUnits, Default: "days", ShowWhen: show("operation", []string{"add", "subtract", "difference", "round"})},
			{Name: "format", Label: "Format", Type: "options", Options: dateFormats, Default: "iso", ShowWhen: show("operation", "format")},
			{Name: "customFormat", Label: "Custom format", Type: "string", Default: "yyyy-MM-dd HH:mm", ShowWhen: show("format", "custom"),
				Description: "Tokens such as yyyy, MM, dd, HH, mm, ss, EEE; text in 'quotes' is kept."},
			{Name: "part", Label: "Part", Type: "options", Options: dateParts, Default: "year", ShowWhen: show("operation", "extract")},
			{Name: "round", Label: "Round", Type: "options", Options: []string{"down", "up"}, Default: "down", ShowWhen: show("operation", "round")},
			{Name: "zone", Label: "Time zone", Type: "string", Description: "An IANA name such as Europe/London; the Flow's when empty."},
			{Name: "outputField", Label: "Output field", Type: "string", Description: "Where the result goes; each operation has a default, such as formattedDate."},
		}}
}
func (dateTimeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (dateTimeNode) Check(n *Node, problem func(string, ...any)) {
	op := optionOr(n, "operation", "format")
	if !slices.Contains(dateOperations, op) {
		problem("unknown operation %q", op)
		return
	}
	checkOption(n, "unit", dateUnits, problem)
	checkOption(n, "format", dateFormats, problem)
	checkOption(n, "part", dateParts, problem)
	checkOption(n, "round", []string{"down", "up"}, problem)
	if z := paramString(n, "zone"); z != "" && !strings.Contains(z, "{{") && exprZone(z) == nil {
		problem("unknown time zone %q", z)
	}
	switch op {
	case "add", "subtract", "format", "extract", "round", "timezone":
		if paramString(n, "date") == "" {
			problem("give the date")
		}
	case "difference":
		if paramString(n, "startDate") == "" || paramString(n, "endDate") == "" {
			problem("give the start and end dates")
		}
	}
	if op == "timezone" && paramString(n, "zone") == "" {
		problem("give the time zone to change to")
	}
}


// dateScript computes one operation; d(x) reads a date, failing clearly.
const dateScript = `(function (p) {
	function d(x, what) {
		var v;
		if (x === null || x === undefined || x === "") throw new Error("the " + what + " is empty");
		if (DateTime.isDateTime(x)) v = x;
		else if (typeof x === "number") v = DateTime.fromMillis(x);
		else {
			v = DateTime.fromISO(String(x));
			if (!v.isValid) v = DateTime.fromHTTP(String(x));
		}
		if (!v.isValid) throw new Error("the " + what + " " + JSON.stringify(x) + " is not a date (" + v.invalidReason + ")");
		return p.zone ? v.setZone(p.zone) : v;
	}
	var o = {};
	switch (p.operation) {
	case "now":
		var now = p.zone ? DateTime.now().setZone(p.zone) : DateTime.now();
		return p.includeTime === false ? now.toISODate() : now.toISO();
	case "add":
	case "subtract":
		o[p.unit] = Number(p.amount);
		if (isNaN(o[p.unit])) throw new Error("the amount is not a number");
		var x = d(p.date, "date");
		return (p.operation === "add" ? x.plus(o) : x.minus(o)).toISO();
	case "format":
		var f = d(p.date, "date");
		switch (p.format) {
		case "date": return f.toISODate();
		case "time": return f.toISOTime();
		case "sql": return f.toSQL();
		case "rfc2822": return f.toRFC2822();
		case "http": return f.toHTTP();
		case "millis": return f.toMillis();
		case "seconds": return f.toUnixInteger();
		case "relative": return f.toRelative();
		case "custom": return f.toFormat(p.customFormat);
		}
		return f.toISO();
	case "extract":
		return d(p.date, "date")[p.part];
	case "difference":
		return d(p.endDate, "end date").diff(d(p.startDate, "start date"), p.unit).as(p.unit);
	case "round":
		var r = d(p.date, "date"), unit = p.unit.replace(/s$/, "");
		return (p.round === "up" ? r.endOf(unit) : r.startOf(unit)).toISO();
	case "timezone":
		return d(p.date, "date").toISO();
	}
	throw new Error("unknown operation " + p.operation);
})`

var dateProg = sync.OnceValues(func() (*goja.Program, error) { return goja.Compile("datetimenode.js", dateScript, false) })

// dateVM is a runtime with the date library in a zone, for one node run.
func dateVM(zone string) (*goja.Runtime, goja.Callable, error) {
	vm := goja.New()
	if err := installDates(vm, zone); err != nil {
		return nil, nil, err
	}
	prog, err := dateProg()
	if err != nil {
		return nil, nil, err
	}
	v, err := vm.RunProgram(prog)
	if err != nil {
		return nil, nil, err
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return nil, nil, errors.New("the date library did not load")
	}
	return vm, fn, nil
}

func (dateTimeNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	vm, fn, err := dateVM(c.r.zone())
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()
	op := optionOr(c.Node, "operation", "format")
	field := paramString(c.Node, "outputField")
	if field == "" {
		field = dateDefaults[op]
	}
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		if z := str(p["zone"]); z != "" && exprZone(z) == nil {
			return nil, fmt.Errorf("item %d: unknown time zone %q", i, z)
		}
		for k, def := range map[string]any{"operation": op, "unit": "days", "format": "iso", "part": "year", "round": "down", "customFormat": "yyyy-MM-dd HH:mm"} {
			if p[k] == nil || p[k] == "" {
				p[k] = def
			}
		}
		timer := time.AfterFunc(2*time.Second, func() { vm.Interrupt("the date operation took too long") })
		v, err := fn(goja.Undefined(), vm.ToValue(p))
		timer.Stop()
		if err != nil {
			var ex *goja.Exception
			if errors.As(err, &ex) {
				return nil, fmt.Errorf("item %d: %s", i, ex.Value().ToObject(vm).Get("message").String())
			}
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		o := cloneItem(it)
		setField(o.JSON, field, exportJSON(v.Export()), true)
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}

// exportJSON makes an exported goja value JSON-shaped: whole numbers
// become float64, like every other number in items.
func exportJSON(v any) any {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case []any:
		for i := range x {
			x[i] = exportJSON(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = exportJSON(x[k])
		}
	}
	return v
}
