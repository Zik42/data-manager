package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
)

var colorEnabled = isTTY(os.Stdout)

func SetColor(enabled bool) {
	colorEnabled = enabled && os.Getenv("NO_COLOR") == "" && isTTY(os.Stdout)
}

func ColorEnabled() bool { return colorEnabled }

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func paint(code, s string) string {
	if !colorEnabled {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Bold(s string) string   { return paint("1", s) }
func Dim(s string) string    { return paint("2", s) }
func Cyan(s string) string   { return paint("36", s) }
func Green(s string) string  { return paint("32", s) }
func Yellow(s string) string { return paint("33", s) }
func Red(s string) string    { return paint("31", s) }
func Blue(s string) string   { return paint("34", s) }

func Successf(format string, args ...any) {
	fmt.Fprintln(os.Stderr, Green("✓")+" "+fmt.Sprintf(format, args...))
}

func Warnf(format string, args ...any) {
	fmt.Fprintln(os.Stderr, Yellow("warning:")+" "+fmt.Sprintf(format, args...))
}

func Noticef(format string, args ...any) {
	fmt.Fprintln(os.Stderr, fmt.Sprintf(format, args...))
}

func Errorf(format string, args ...any) {
	fmt.Fprintln(os.Stderr, Red("error:")+" "+fmt.Sprintf(format, args...))
}

func HumanSize(n int64) string {
	if n < 0 {
		return "?"
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	value := float64(n)
	for _, unit := range units {
		value /= 1024
		if value < 1024 {
			if value >= 10 {
				return fmt.Sprintf("%.0f %s", value, unit)
			}
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return fmt.Sprintf("%.1f EB", value/1024)
}

func ShortID(id string) string {
	if len(id) > 16 {
		return id[:16]
	}
	return id
}

func Table(headers []string, rows [][]string) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(headers, "\t"))
	for _, row := range rows {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
}

func JSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func Confirm(prompt string, yes bool) (bool, error) {
	if yes {
		return true, nil
	}
	if !isTTY(os.Stdin) {
		return false, fmt.Errorf("confirmation required; pass --yes")
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}

func Plural(n int, one, many string) string {
	if n == 1 {
		return strconv.Itoa(n) + " " + one
	}
	return strconv.Itoa(n) + " " + many
}
