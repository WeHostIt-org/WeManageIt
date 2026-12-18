package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"wemanageit/internal/behave"
)

// securityHunt runs the behaviour detectors over log files on disk, with
// no Core: for incident response on a machine not yet enrolled. It reads
// only the path it is given and writes only to stdout or --out.
func (c *CLI) securityHunt(args []string) error {
	usage := errors.New("usage: wmi security hunt <path> [--format text|json|csv|html] [--out FILE] [--window 24h] [--detectors a,b|all] [--exclude ADDR,RANGE,...] [--baseline-days 14]")
	fs := flag.NewFlagSet("security hunt", flag.ContinueOnError)
	format := fs.String("format", "text", "text, json, csv or html")
	out := fs.String("out", "", "write to this file instead of the screen")
	window := fs.Duration("window", 24*time.Hour, "look at the last part of the logs; what comes before is the baseline")
	detectors := fs.String("detectors", "", "detectors to run, comma-separated, or all (default: those on by default)")
	exclude := fs.String("exclude", "", "addresses and ranges to leave out, comma-separated")
	baselineDays := fs.Int("baseline-days", 14, "days of history a full baseline covers")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usage
	}
	switch *format {
	case "text", "json", "csv", "html":
	default:
		return errors.New("--format is text, json, csv or html")
	}
	if *window <= 0 || *baselineDays < 1 || *baselineDays > 90 {
		return errors.New("--window must be positive and --baseline-days 1 to 90")
	}
	cfg := behave.Config{BaselineDays: *baselineDays}
	if *detectors != "" {
		cfg.On = map[string]bool{}
		for _, name := range strings.Split(*detectors, ",") {
			name = strings.TrimSpace(name)
			if name == "all" {
				for _, d := range behave.Detectors {
					cfg.On[d.Name] = true
				}
				continue
			}
			if _, ok := behave.Lookup(name); !ok {
				var names []string
				for _, d := range behave.Detectors {
					names = append(names, d.Name)
				}
				return fmt.Errorf("no detector %q: use %s or all", name, strings.Join(names, ", "))
			}
			cfg.On[name] = true
		}
	}
	if *exclude != "" {
		if cfg.Exclude.Networks, err = behave.ParseNetworks(strings.Split(*exclude, ",")); err != nil {
			return err
		}
	}
	in, sources, full, err := behave.ReadPath(rest[0], time.Now().UTC())
	if err != nil {
		return err
	}
	lo, hi := behave.Span(in)
	if hi.IsZero() {
		lo, hi = time.Now().UTC(), time.Now().UTC()
	}
	cut := hi.Add(-*window)
	if cut.Before(lo) {
		cut = lo
	}
	w, base := behave.Split(in, cut)
	res := behave.Run(w, base, cfg, cut, hi)
	res.Truncated = res.Truncated || full
	var dst io.Writer = c.Stdout
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("cannot write %s: %w", *out, err)
		}
		defer f.Close()
		dst = f
	}
	switch *format {
	case "json":
		err = behave.WriteJSON(dst, res)
	case "csv":
		err = behave.WriteCSV(dst, res.Findings)
	case "html":
		err = behave.WriteHTML(dst, res, sources)
	default:
		behave.WriteText(dst, res, sources)
	}
	if err == nil && *out != "" {
		fmt.Fprintf(c.Stdout, "Saved %d findings to %s\n", len(res.Findings), *out)
	}
	return err
}
