package main

import (
	"fmt"
	"os"
	"time"

	"github.com/jasoncarey/jmux/internal/diagnostic"
)

func main() {
	start := time.Now()
	diagnostic.Start(os.Args[1:])
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "jmux:", err)
		if code == 0 {
			code = 1
		}
	}
	diagnostic.Record("command.end", start, err, "exit_code", code)
	os.Exit(code)
}
