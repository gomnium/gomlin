package activity

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Permission details survive the live feed. Retain only the small set of
// display fields an operator needs. Suppress likely credential-bearing text.
var privateArgument = regexp.MustCompile(`(?i)(token|passw(or)?d|passwd|secret|api[-_]?key|credential|authorization|bearer\s|basic\s|cookie|private[-_ ]?key|BEGIN [A-Z ]*KEY|--user(?:name)?\b|(?:^|\s)-[uH]\s|https?://[^/\s]+@|(?:glpat-|gh[pousr]_|sk-)[\w-]+)`)

func safePermissionText(s string) string {
	if privateArgument.MatchString(s) {
		return "[sensitive details hidden]"
	}
	s = strings.Join(strings.Fields(visible(s)), " ")
	if len(s) <= 512 {
		return s
	}
	n := 512
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// Match any prior tool title by both issuing session and ACP call ID. An
// adapter may omit unchanged fields in its subsequent permission request.
func (f *Feed) PermissionText(session string, tool, meta json.RawMessage) string {
	var u struct {
		ToolCallID, Kind, Title string
		RawInput                struct {
			Command                    json.RawMessage
			Cmd, Justification, Reason string
		}
	}
	_ = json.Unmarshal(tool, &u)
	command := u.RawInput.Cmd
	if len(u.RawInput.Command) > 0 {
		var plain string
		var argv []string
		if json.Unmarshal(u.RawInput.Command, &plain) == nil && plain != "" {
			command = plain
		} else if json.Unmarshal(u.RawInput.Command, &argv) == nil {
			command = strings.Join(argv, " ")
		}
	}
	description := u.Title
	if description == "" || description == "Run a command" {
		for _, a := range f.agents {
			if a.ID != session {
				continue
			}
			for _, t := range a.Tools {
				if t.ID == u.ToolCallID && t.Title != "" {
					description = t.Title
					break
				}
			}
		}
	}
	detail := ""
	if command != "" {
		detail = "Requested command: " + safePermissionText(command)
	} else if description != "" && description != "Run a command" {
		detail = "Tool description: " + safePermissionText(description)
	} else if u.Kind == "execute" {
		detail = "Command text unavailable from the adapter."
	}
	var prompt struct {
		Permission struct{ Description string } `json:"permission_prompt"`
	}
	_ = json.Unmarshal(meta, &prompt)
	reason := u.RawInput.Justification
	if reason == "" {
		reason = u.RawInput.Reason
	}
	if reason == "" {
		reason = prompt.Permission.Description
	}
	if reason != "" {
		if detail != "" {
			detail += "\n"
		}
		detail += "Agent's reason: " + safePermissionText(reason)
	}
	return detail
}
