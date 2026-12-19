package main

import (
	"flag"
	"fmt"
	"os"

	"fishtool/internal/genapitypes"
)

func main() {
	_ = flag.Bool("v3", true, "emit frontend wire contract (always enabled)")
	out := flag.String("out", "", "optional output file path")
	flag.Parse()

	src, err := genapitypes.GenerateV3()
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
