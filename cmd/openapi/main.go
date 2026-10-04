// Command openapi exports the same contract served by GET /api/openapi.json.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"wemanageit/internal/modules/api"
)

func main() {
	out := flag.String("out", "", "output file; default stdout")
	flag.Parse()
	b, err := json.MarshalIndent(api.Specification(), "", "  ")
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
