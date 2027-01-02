package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const sessionHookSuffix = " session hook"
const customHookMarker = " # droids-mem"

// sessionHookRe finds our command however the user wrote it: with ~, $HOME or
// quotes, after variables, or before a redirect.
var sessionHookRe = regexp.MustCompile(`(^|[\s/\\"'])(droids-mem|dm)(\.exe)?["']? session hook\b`)

func sessionHookCommand(self string) string {
	command := self
	if strings.ContainsFunc(command, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./-", r)
	}) {
		command = "'" + strings.ReplaceAll(command, "'", "'\\''") + "'"
	}
	command += sessionHookSuffix
	if !sessionHookRe.MatchString(command) {
		command += customHookMarker
	}
	return command
}

func isSessionHook(hook map[string]any) bool {
	command, _ := hook["command"].(string)
	return hook["type"] == "command" &&
		(sessionHookRe.MatchString(command) || strings.HasSuffix(command, sessionHookSuffix+customHookMarker))
}

func readHookSettings(path string) (map[string]any, map[string]any, error) {
	settings := map[string]any{}
	hooks := map[string]any{}
	b, err := os.ReadFile(path) // #nosec G304 -- host settings file
	if errors.Is(err, os.ErrNotExist) {
		return settings, hooks, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if err := decoder.Decode(&settings); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var trailing any
	if settings == nil || decoder.Decode(&trailing) != io.EOF {
		return nil, nil, fmt.Errorf("parse %s: expected one JSON object", path)
	}
	if raw, exists := settings["hooks"]; exists {
		var ok bool
		if hooks, ok = raw.(map[string]any); !ok {
			return nil, nil, fmt.Errorf("parse %s: hooks must be an object", path)
		}
	}
	return settings, hooks, nil
}

// editHookSettings updates individual commands, preserving other handlers in each group.
func editHookSettings(path, command string) ([]string, error) {
	settings, hooks, err := readHookSettings(path)
	if err != nil {
		return nil, err
	}
	changed := []string{}
	for _, event := range claudeHookEvents {
		rawGroups, exists := hooks[event.name]
		groups, ok := rawGroups.([]any)
		if exists && !ok {
			return nil, fmt.Errorf("parse %s: %s must be an array", path, event.name)
		}
		kept := make([]any, 0, len(groups))
		canonical, edited := false, false
		for _, raw := range groups {
			group, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("parse %s: %s group must be an object", path, event.name)
			}
			commands, ok := group["hooks"].([]any)
			if !ok {
				return nil, fmt.Errorf("parse %s: %s group hooks must be an array", path, event.name)
			}
			matcher, _ := group["matcher"].(string)
			remaining := make([]any, 0, len(commands))
			for _, rawHook := range commands {
				hook, ok := rawHook.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("parse %s: %s hook must be an object", path, event.name)
				}
				if !isSessionHook(hook) {
					remaining = append(remaining, rawHook)
					continue
				}
				if command != "" && !canonical && matcher == event.matcher {
					canonical = true
					if hook["command"] != command {
						hook["command"] = command
						edited = true
					}
					remaining = append(remaining, hook)
					continue
				}
				edited = true
			}
			if len(remaining) == 0 && len(commands) != 0 {
				continue
			}
			group["hooks"] = remaining
			kept = append(kept, group)
		}
		if command != "" && !canonical {
			kept = append(kept, newHookEntry(event.matcher, command))
			edited = true
		}
		if !edited {
			continue
		}
		changed = append(changed, event.name)
		if len(kept) == 0 {
			delete(hooks, event.name)
		} else {
			hooks[event.name] = kept
		}
	}
	if len(changed) == 0 {
		return changed, nil
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	} else {
		settings["hooks"] = hooks
	}
	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create settings dir: %w", err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return changed, nil
}
