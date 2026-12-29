package main

import (
	"flag"
	"fmt"
	"os"

	"phishguard/internal/genapitypes"
)

func main() {
	out := flag.String("out", "", "optional output file path")
	flag.Parse()

	src, err := genapitypes.Generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "genapitypes:", err)
		os.Exit(1)
	}
	if *out != "" {
		if err := os.WriteFile(*out, []byte(src), 0644); err != nil {
			fmt.Fprintln(os.Stderr, "genapitypes write:", err)
			os.Exit(1)
		}
		return
	}
	fmt.Print(src)
}
