// Command openapi exports the same contract served by GET /api/openapi.json.
// With -edition it exports what that edition serves (docs/EDITIONS.md);
// without it, the full edition's, which is docs/openapi.json.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"wemanageit/internal/edition"
	"wemanageit/internal/modules/api"
)

func main() {
	out := flag.String("out", "", "output file; default stdout")
	id := flag.String("edition", edition.Full, "edition whose contract to export: full, status, observe, vulnerabilities or backup")
	flag.Parse()
	e, err := edition.Get(*id)
	if err != nil {
		log.Fatal(err)
	}
	b, err := json.MarshalIndent(api.SpecificationFor(e), "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	b = append(b, '\n')
	if *out == "" {
		_, err = os.Stdout.Write(b)
	} else {
		err = os.WriteFile(*out, b, 0644)
	}
	if err != nil {
		log.Fatal(err)
	}
}
