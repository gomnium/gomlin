package planner

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// DraftTitle chooses a single-line provider title. Old conversation drafts
// stored the speaker label on the first line of the description.
func DraftTitle(existing, session, proposal, request string) string {
	for _, candidate := range []string{existing, session, proposal} {
		title := titleLine(candidate)
		if title != "" && title != "You" && title != "Planner" {
			return title
		}
	}
	for line := range strings.SplitSeq(request, "\n") {
		switch title := titleLine(line); title {
		case "", "You":
			continue
		case "Planner":
			return "Untitled draft"
		default:
			return title
		}
	}
	return "Untitled draft"
}

func titleLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.Join(strings.FieldsFunc(line, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	count := 0
	for i, r := range line {
		if count == 120 || i+utf8.RuneLen(r) > 255 {
			return strings.TrimSpace(line[:i])
		}
		count++
	}
	return line
}
