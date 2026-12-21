// Package toon encodes uniform rows as compact tables: field names appear once
// in a header instead of on every row, as JSON would repeat them.
package toon

import (
	"strconv"
	"strings"
)

// Header opens a table of n rows.
func Header(name string, n int, keys []string) string {
	return name + "[" + strconv.Itoa(n) + "]{" + strings.Join(keys, ",") + "}:\n"
}

// Row encodes one row in header order.
func Row(vals ...string) string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = Quote(v)
	}
	return "  " + strings.Join(out, ",") + "\n"
}

var escape = strings.NewReplacer(`"`, `\"`, "\n", `\n`, "\r", `\r`)

// Quote wraps a value only when it holds the delimiter, a quote or a line
// break, so no value can end its cell or forge a row.
func Quote(s string) string {
	if strings.ContainsAny(s, ",\"\n\r") {
		return `"` + escape.Replace(s) + `"`
	}
	return s
}
