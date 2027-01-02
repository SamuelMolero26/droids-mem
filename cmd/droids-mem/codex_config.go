package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const codexMCPMarker = "[mcp_servers.droids-mem]"

var codexServerKey = []string{"mcp_servers", "droids-mem"}
var codexMemEnv = []string{"DROIDS_MEM_PROJECT", "DROIDS_MEM_HOME", "DROIDS_MEM_DB"}

// codexApproval lets agents use the tools without a prompt per call, which
// codex exec cannot show and cancels. A mode set for one tool still wins.
const codexApprovalKey = "default_tools_approval_mode"
const codexApproval = codexApprovalKey + ` = "approve"`

var codexStdioArgs = regexp.MustCompile(`^\[\s*(?:"serve"|'serve')\s*,\s*(?:"--stdio"|'--stdio')\s*(?:,\s*)?\]$`)

func codexHome() (string, error) {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".codex"), nil
}

func tomlQuote(value string) string {
	quoted, _ := json.Marshal(value)
	return string(quoted)
}

func codexMCPBlock(self string) string {
	return fmt.Sprintf(
		"%s\ncommand = %s\nargs = [\"serve\", \"--stdio\"]\nenv_vars = [%s]\n%s\n",
		codexMCPMarker, tomlQuote(self), codexEnvValues(codexMemEnv), codexApproval,
	)
}

func codexEnvValues(names []string) string {
	values := make([]string, 0, len(names))
	for _, name := range names {
		values = append(values, tomlQuote(name))
	}
	return strings.Join(values, ", ")
}

func readCodexConfig(path string) (string, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- Codex config file
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return string(b), nil
}

// editCodexConfig keeps unrelated TOML statements byte-for-byte. An empty
// command removes the managed server. A reinstall updates only stdio entries.
func editCodexConfig(content, self string) (string, bool, error) {
	statements, err := tomlStatements(content)
	if err != nil {
		return content, false, err
	}
	var table []string
	var kept strings.Builder
	present, stdio, approval, removedSuffix := false, false, false, false
	commandIndex, commandOffset := -1, 0
	envIndex, envOffset := -1, 0
	var prefix string
	for i, statement := range statements {
		line := strings.TrimSpace(statement)
		if line == "" || line[0] == '#' {
			if self != "" || !isCodexServerKey(table) || line != "" {
				kept.WriteString(statement)
				if line != "" {
					removedSuffix = false
				}
			}
			continue
		}
		if line[0] == '[' {
			open, close := "[", "]"
			if strings.HasPrefix(line, "[[") {
				open, close = "[[", "]]"
			}
			key, rest := tomlKey(strings.TrimPrefix(line, open))
			comment, found := strings.CutPrefix(rest, close)
			if len(key) == 0 || !found || !onlyTOMLComment(comment) {
				return content, false, errors.New("invalid TOML table header")
			}
			table = key
			if isCodexServerKey(table) {
				present = present || slices.Equal(table, codexServerKey)
				if self == "" {
					present = true
					removedSuffix = true
					continue
				}
			}
			kept.WriteString(statement)
			removedSuffix = false
			continue
		}

		key, rest := tomlKey(line)
		value, assignment := strings.CutPrefix(rest, "=")
		if len(key) == 0 || !assignment {
			return content, false, errors.New("invalid TOML assignment")
		}
		path := append(slices.Clone(table), key...)
		rootInline := slices.Equal(path, codexServerKey[:1])
		serverInline := self != "" && slices.Equal(path, codexServerKey)
		if rootInline || serverInline {
			var next string
			var err error
			if rootInline {
				next, err = editInlineCodexServers(value, self)
			} else {
				next, err = editInlineCodexStdio(value, "", self)
			}
			if err != nil {
				return content, false, err
			}
			offset := strings.Index(statement, line) + len(line) - len(value)
			statements[i] = statement[:offset] + next + statement[offset+len(value):]
			return strings.Join(statements, ""), next != value, nil
		}
		if !isCodexServerKey(path) {
			kept.WriteString(statement)
			removedSuffix = false
			continue
		}
		if self == "" {
			present = true
			removedSuffix = true
			continue
		}
		if len(path) != len(codexServerKey)+1 {
			continue
		}
		switch path[len(codexServerKey)] {
		case "command":
			present = true
			commandIndex = i
			commandOffset = strings.Index(statement, line) + len(line) - len(value)
			if prefix = strings.Join(codexServerKey[len(table):], "."); prefix != "" {
				prefix += "."
			}
		case "url":
			present = true
		case "args":
			stdio = isCodexStdioArgs(value)
		case "env_vars":
			envIndex = i
			envOffset = strings.Index(statement, line) + len(line) - len(value)
		case codexApprovalKey:
			approval = true
		}
	}
	if self == "" {
		if !present {
			return content, false, nil
		}
		next := kept.String()
		if removedSuffix && strings.HasSuffix(next, "\n\n") {
			// Installation adds one line break as a separator.
			next = strings.TrimSuffix(next, "\n")
		}
		return next, true, nil
	}
	if present {
		if !stdio || commandIndex < 0 {
			return content, false, nil
		}
		statement := statements[commandIndex]
		statements[commandIndex] = statement[:commandOffset] + updateCodexCommand(statement[commandOffset:], self)
		missing := ""
		if !approval {
			missing = prefix + codexApproval + "\n"
		}
		if envIndex < 0 {
			missing = prefix + "env_vars = [" + codexEnvValues(codexMemEnv) + "]\n" + missing
		} else {
			statement = statements[envIndex]
			next, err := addCodexEnvVars(statement[envOffset:])
			if err != nil {
				return content, false, err
			}
			statements[envIndex] = statement[:envOffset] + next
		}
		if missing != "" {
			statements[commandIndex] = strings.TrimSuffix(statements[commandIndex], "\n") + "\n" + missing
		}
		next := strings.Join(statements, "")
		return next, next != content, nil
	}
	sep := ""
	if content != "" {
		sep = "\n"
		if !strings.HasSuffix(content, "\n") {
			sep = "\n\n"
		}
	}
	return content + sep + codexMCPBlock(self), true, nil
}

func isCodexStdioArgs(value string) bool {
	var uncommented strings.Builder
	start := 0
	err := walkTOML(value, func(i, _ int) {
		if value[i] != '#' {
			return
		}
		uncommented.WriteString(value[start:i])
		newline := strings.IndexByte(value[i:], '\n')
		if newline < 0 {
			start = len(value)
		} else {
			start = i + newline
		}
	})
	uncommented.WriteString(value[start:])
	return err == nil && codexStdioArgs.MatchString(strings.TrimSpace(uncommented.String()))
}

func updateCodexCommand(value, self string) string {
	literal := strings.TrimLeft(value, " \t")
	command, rest, ok := tomlQuotedKey(literal)
	if !ok || !onlyTOMLComment(rest) || command == self {
		return value
	}
	return value[:len(value)-len(literal)] + tomlQuote(self) + rest
}

func onlyTOMLComment(text string) bool {
	text = strings.TrimSpace(text)
	return text == "" || strings.HasPrefix(text, "#")
}

func addCodexEnvVars(value string) (string, error) {
	array := strings.TrimLeft(value, " \t")
	if !strings.HasPrefix(array, "[") {
		return "", errors.New("expected Codex env_vars array")
	}
	values := map[string]bool{}
	body := array[1:]
	empty := true
	for body != "" {
		body = strings.TrimLeft(body, " \t\r\n")
		if body == "" || body[0] == ']' {
			break
		}
		switch body[0] {
		case '#':
			_, body, _ = strings.Cut(body, "\n")
		case '\'', '"':
			word, rest, ok := tomlQuotedKey(body)
			if !ok {
				return "", errors.New("invalid TOML string in Codex env_vars array")
			}
			values[word] = true
			body = rest
			empty = false
		default:
			body = body[1:]
			empty = false
		}
	}
	missing := []string{}
	for _, name := range codexMemEnv {
		if !values[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return value, nil
	}
	index := len(value) - len(array) + 1
	separator := ""
	if !empty {
		separator = ", "
	}
	return value[:index] + codexEnvValues(missing) + separator + value[index:], nil
}

func isCodexServerKey(key []string) bool {
	return len(key) >= len(codexServerKey) && slices.Equal(key[:len(codexServerKey)], codexServerKey)
}

// tomlKey reads a dotted path up to an assignment or table delimiter.
func tomlKey(text string) ([]string, string) {
	key := []string{}
	for {
		text = strings.TrimLeft(text, " \t")
		if text == "" {
			return nil, ""
		}
		if text[0] == '\'' || text[0] == '"' {
			word, rest, ok := tomlQuotedKey(text)
			if !ok {
				return nil, ""
			}
			key = append(key, word)
			text = rest
		} else {
			end := strings.IndexAny(text, " \t.]=\r\n")
			if end <= 0 {
				return nil, ""
			}
			key = append(key, text[:end])
			text = text[end:]
		}
		text = strings.TrimLeft(text, " \t")
		var dotted bool
		text, dotted = strings.CutPrefix(text, ".")
		if !dotted {
			return key, text
		}
	}
}

func tomlQuotedKey(text string) (string, string, bool) {
	if len(text) < 2 || (text[0] != '\'' && text[0] != '"') {
		return "", "", false
	}
	if len(text) >= 3 && text[0] == text[1] && text[0] == text[2] {
		return "", "", false
	}
	for i := 1; i < len(text); i++ {
		if text[i] == '\\' && text[0] == '"' {
			i++
			continue
		}
		if text[i] == text[0] {
			if text[0] == '\'' {
				return text[1:i], text[i+1:], true
			}
			value, err := strconv.Unquote(text[:i+1])
			return value, text[i+1:], err == nil
		}
	}
	return "", "", false
}

// tomlStatements finds logical line boundaries without interpreting values.
// Quotes, arrays, and inline tables can contain text resembling table headers.
func tomlStatements(content string) ([]string, error) {
	statements := []string{}
	start := 0
	err := walkTOML(content, func(i, nesting int) {
		if content[i] == '\n' && nesting == 0 {
			statements = append(statements, content[start:i+1])
			start = i + 1
		}
	})
	if start < len(content) {
		statements = append(statements, content[start:])
	}
	return statements, err
}

func walkTOML(content string, outsideString func(i, nesting int)) error {
	nesting := 0
	var quote byte
	multiline := false
	for i := 0; i < len(content); i++ {
		c := content[i]
		if quote != 0 {
			if quote == '"' && c == '\\' {
				i++
				continue
			}
			if c != quote {
				continue
			}
			if multiline {
				if i+2 >= len(content) || content[i+1] != c || content[i+2] != c {
					continue
				}
				for i+1 < len(content) && content[i+1] == c {
					i++
				}
			}
			quote = 0
			continue
		}
		outsideString(i, nesting)
		switch c {
		case '#':
			newline := strings.IndexByte(content[i:], '\n')
			if newline < 0 {
				i = len(content)
			} else {
				i += newline - 1
			}
		case '\'', '"':
			quote = c
			multiline = i+2 < len(content) && content[i+1] == c && content[i+2] == c
			if multiline {
				i += 2
			}
		case '[', '{':
			nesting++
		case ']', '}':
			nesting--
			if nesting < 0 {
				return errors.New("unbalanced TOML brackets")
			}
		}
	}
	if quote != 0 || nesting != 0 {
		return errors.New("unterminated TOML string or bracket")
	}
	return nil
}
