// Package cleanup reports cleanup failures without replacing the original command result.
package cleanup

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
)

func Close(c io.Closer) {
	if err := c.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "jmux: close:", err)
	}
}

func Rollback(tx *sql.Tx) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		fmt.Fprintln(os.Stderr, "jmux: rollback:", err)
	}
}

func RemoveAll(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, "jmux: removing temporary directory:", err)
	}
}
