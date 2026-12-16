package main

import (
	"fmt"
	"os"
)

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "jmux:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
