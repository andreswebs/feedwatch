// Package texttable lays out command results for --format text: named values one
// per line, followed by aligned tables. It is a leaf package so that both the
// library's result types and the command-line frontend can use it.
package texttable

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// Field is one scalar of a result, printed as "name: value".
type Field struct {
	Name  string
	Value any
}

// Table is a list of a result. Name labels it within a report and is not printed
// by Write.
type Table struct {
	Name   string
	Header []string
	Rows   [][]string
}

// Write prints the table with its header. An empty cell becomes a dash, so every
// column is present.
func (t Table) Write(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, strings.Join(t.Header, "\t")); err != nil {
		return err
	}
	for _, row := range t.Rows {
		cells := make([]string, len(row))
		for i, c := range row {
			cells[i] = cell(c)
		}
		if _, err := fmt.Fprintln(tw, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// Report prints the fields, then each table that has rows under its name.
func Report(w io.Writer, fields []Field, tables ...Table) error {
	for _, f := range fields {
		if _, err := fmt.Fprintf(w, "%s: %v\n", f.Name, f.Value); err != nil {
			return err
		}
	}
	for _, t := range tables {
		if len(t.Rows) == 0 {
			continue
		}
		if _, err := fmt.Fprintf(w, "\n%s:\n", t.Name); err != nil {
			return err
		}
		if err := t.Write(w); err != nil {
			return err
		}
	}
	return nil
}

// cell keeps a value on its own row and column: feed content and error messages
// may contain the line breaks and tabs that delimit the table.
func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "-"
	}
	return s
}
