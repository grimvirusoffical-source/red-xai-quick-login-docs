package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

var stdinReader = bufio.NewReader(os.Stdin)

// readSecret reads a value: "-" = one line (or all) of stdin; "" = prompt without echo on a terminal.
// Values never come from command-line arguments (they would land in shell history and ps).
func readSecret(arg, prompt string) ([]byte, error) {
	if arg != "" && arg != "-" {
		return nil, errors.New("pass secret values on stdin (use -), never as an argument")
	}
	if arg == "" && isTTY(os.Stdin) {
		fmt.Fprint(os.Stderr, prompt+": ")
		restore := echoOff()
		line, err := stdinReader.ReadString('\n')
		restore()
		fmt.Fprintln(os.Stderr)
		if err != nil && err != io.EOF {
			return nil, err
		}
		return []byte(strings.TrimRight(line, "\r\n")), nil
	}
	b, err := io.ReadAll(io.LimitReader(stdinReader, 1<<20))
	if err != nil {
		return nil, err
	}
	s := strings.TrimRight(string(b), "\r\n")
	if s == "" {
		return nil, errors.New("nothing on stdin")
	}
	return []byte(s), nil
}

func readLine(prompt string) string {
	fmt.Fprint(os.Stderr, prompt+": ")
	l, _ := stdinReader.ReadString('\n')
	return strings.TrimSpace(l)
}

var jsonOut bool

func out(v interface{}, human func()) {
	if jsonOut || human == nil {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(v)
		return
	}
	human()
}

func readJSONFile(path string, v interface{}) error {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(stdinReader)
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
