// Command promqlconformance runs the PromQL conformance cases and writes
// the report page (docs/PROMQL-CONFORMANCE.md).
package main

import (
	"flag"
	"fmt"
	"os"

	"wemanageit/internal/telemetry/promql/promqltest"
)

func main() {
	out := flag.String("out", "", "write the report here (default: standard output)")
	flag.Parse()
	cases, err := promqltest.RunAll()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	md := promqltest.Markdown(cases)
	if *out == "" {
		fmt.Print(md)
		return
	}
	if err := os.WriteFile(*out, []byte(md), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	all, _ := promqltest.Summary(cases)
	fmt.Printf("%d cases: %d passed, %d failed, %d refused\n", all.Total, all.Pass, all.Fail, all.Refused)
}
