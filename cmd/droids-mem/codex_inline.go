package main

import (
	"errors"
	"fmt"
	"strings"
)

type inlineField struct {
	key                                   []string
	leading, start, value, end, delimiter int
}

func inlineTriviaLen(text string) int {
	rest := text
	for {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(rest, "#") {
			return len(text) - len(rest)
		}
		_, rest, _ = strings.Cut(rest, "\n")
	}
}

// inlineTOMLFields records top-level field spans so edits leave sibling text intact.
func inlineTOMLFields(table string) ([]inlineField, error) {
	open := strings.IndexByte(table, '{')
	if open < 0 || strings.TrimSpace(table[:open]) != "" {
		return nil, errors.New("expected TOML inline table")
	}
	fields := []inlineField{}
	start, close, comment := open+1, -1, -1
	var invalid bool
	err := walkTOML(table, func(i, nesting int) {
		if close >= 0 || nesting != 1 {
			return
		}
		switch table[i] {
		case '#':
			if comment < 0 {
				comment = i
			}
			return
		case ' ', '\t', '\r', '\n':
			return
		case ',', '}':
		default:
			comment = -1
			return
		}
		last := i
		if comment >= 0 {
			last = comment
		}
		at := start + inlineTriviaLen(table[start:last])
		part := strings.TrimRight(table[at:last], " \t\r\n")
		if part != "" {
			key, rest := tomlKey(part)
			value, found := strings.CutPrefix(rest, "=")
			if len(key) == 0 || !found || strings.TrimSpace(value) == "" {
				invalid = true
				return
			}
			end := at + len(part)
			fields = append(fields, inlineField{
				key: key, leading: start, start: at, value: end - len(value), end: end, delimiter: i,
			})
		} else if table[i] == ',' {
			invalid = true
		}
		if table[i] == '}' {
			close = i
		}
		start = i + 1
		comment = -1
	})
	if err != nil {
		return nil, err
	}
	if invalid || close < 0 || !onlyTOMLComment(table[close+1:]) {
		return nil, errors.New("invalid TOML inline table")
	}
	return fields, nil
}

func appendInlineField(table string, fields []inlineField, assignment string) string {
	at := strings.IndexByte(table, '{') + 1
	if len(fields) > 0 {
		at = fields[len(fields)-1].end
		assignment = ", " + assignment
	}
	return table[:at] + assignment + table[at:]
}

func editInlineCodexServers(table, self string) (string, error) {
	fields, err := inlineTOMLFields(table)
	if err != nil {
		return "", err
	}
	server := codexServerKey[1]
	if self == "" {
		var output strings.Builder
		start := 0
		for i := 0; i < len(fields); {
			if fields[i].key[0] != server {
				i++
				continue
			}
			first := i
			for i < len(fields) && fields[i].key[0] == server {
				i++
			}
			begin, end := fields[first].start, fields[i-1].end
			if first > 0 {
				prior := fields[first-1]
				begin = prior.end
				if strings.Contains(table[prior.end:prior.delimiter], "#") {
					begin = prior.delimiter
				}
			} else {
				leading := fields[first].leading
				if strings.TrimSpace(table[leading:begin]) == "" {
					begin = leading
				}
				if i < len(fields) {
					end = fields[i].leading
				} else if comma := end + inlineTriviaLen(table[end:]); comma < len(table) && table[comma] == ',' {
					end = comma + 1
				}
			}
			output.WriteString(table[start:begin])
			start = end
		}
		output.WriteString(table[start:])
		return output.String(), nil
	}
	for _, field := range fields {
		if field.key[0] != server {
			continue
		}
		if len(field.key) > 1 {
			return editInlineCodexStdio(table, server, self)
		}
		next, err := editInlineCodexStdio(table[field.value:field.end], "", self)
		if err != nil {
			return "", err
		}
		return table[:field.value] + next + table[field.end:], nil
	}
	entry := fmt.Sprintf(
		"%s = { command = %s, args = [\"serve\", \"--stdio\"], env_vars = [%s], %s }",
		server, tomlQuote(self), codexEnvValues(codexMemEnv), codexApproval,
	)
	return appendInlineField(table, fields, entry), nil
}

func editInlineCodexStdio(table, prefix, self string) (string, error) {
	fields, err := inlineTOMLFields(table)
	if err != nil {
		return "", err
	}
	var command, env *inlineField
	stdio, approval := false, false
	for _, field := range fields {
		key := field.key
		if prefix != "" && key[0] == prefix {
			key = key[1:]
		} else if prefix != "" {
			continue
		}
		if len(key) != 1 {
			continue
		}
		switch key[0] {
		case "command":
			command = &field
		case "env_vars":
			env = &field
		case "args":
			stdio = isCodexStdioArgs(table[field.value:field.end])
		case codexApprovalKey:
			approval = true
		}
	}
	if command == nil || !stdio {
		return table, nil
	}
	if prefix != "" {
		prefix += "."
	}
	if !approval {
		table = appendInlineField(table, fields, prefix+codexApproval)
	}
	if env == nil {
		table = appendInlineField(table, fields, prefix+"env_vars = ["+codexEnvValues(codexMemEnv)+"]")
	}
	// Edit back to front so the earlier value span stays valid.
	if env != nil && env.value < command.value {
		table = replaceInlineValue(table, *command, updateCodexCommand(table[command.value:command.end], self))
		command = nil
	}
	if env != nil {
		next, err := addCodexEnvVars(table[env.value:env.end])
		if err != nil {
			return "", err
		}
		table = replaceInlineValue(table, *env, next)
	}
	if command != nil {
		table = replaceInlineValue(table, *command, updateCodexCommand(table[command.value:command.end], self))
	}
	return table, nil
}

func replaceInlineValue(table string, field inlineField, value string) string {
	return table[:field.value] + value + table[field.end:]
}
