package main

import (
	"io"
	"log"
	"os"
	"path/filepath"

	"dku/internal/config"
)

// journalMax is the size past which the journal starts again empty. It records
// what the window did — a build started, a dataset renamed, a zone that could
// not be read — which is worth having the day something went wrong and not
// worth a file that grows for a year.
const journalMax = 2 << 20

// JournalPath is where the window writes what it did.
func journalPath() string { return filepath.Join(config.Dir(), "dku.log") }

// divertLog sends the process's log to the journal file rather than to the
// terminal. The window is the interface; a terminal filling with "ui: build …"
// lines behind it is noise nobody asked for, and the terminal is kept for what
// someone has to act on — an error, the address `dku serve` listens on.
//
// A journal that cannot be opened is not a reason to write to the terminal
// after all: the log is then dropped.
func divertLog() {
	path := journalPath()
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() > journalMax {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if f, err := os.OpenFile(path, flags, 0o600); err == nil {
			log.SetOutput(f)
			return
		}
	}
	log.SetOutput(io.Discard)
}
