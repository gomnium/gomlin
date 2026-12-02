package planner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	criteriaHeading = regexp.MustCompile(`(?i)^#{1,6}[ \t]+acceptance criteria[ \t]*#*[ \t]*$`)
	markdownHeading = regexp.MustCompile(`^#{1,6}[ \t]+`)
	criterionLine   = regexp.MustCompile(`^([1-9][0-9]*)[.)][ \t]+(\S.*)`)
	markdownFence   = regexp.MustCompile("^(`{3,}|~{3,})")
)

// NumberedCriteria counts explicit criterion IDs in the acceptance section.
func NumberedCriteria(body string) int {
	return len(CriterionTexts(body))
}

// CriterionTexts returns criterion text in ID order, starting at ID 1.
func CriterionTexts(body string) []string {
	var fence string
	var inSection, itemFence, paragraph bool
	var indent, blanks int
	var criteria []string
	for raw := range strings.SplitSeq(body, "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		line := strings.TrimSpace(raw)
		content := strings.TrimLeft(raw, " \t")
		padding := markdownColumn(raw[:len(raw)-len(content)], 0)
		inItem := indent > 0 && padding >= indent
		// An outdented nonblank line ends a fence that was left open
		// inside the list item.
		if fence != "" && itemFence && !inItem && line != "" {
			fence = ""
		}
		if fence != "" {
			if itemFence {
				criteria[len(criteria)-1] += "\n" + stripListIndent(raw, min(indent, padding))
			}
			if len(line) >= len(fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if mark := markdownFence.FindString(line); mark != "" {
			fence, itemFence = mark, inItem
			paragraph = false
			if itemFence {
				criteria[len(criteria)-1] += strings.Repeat("\n", blanks+1) + stripListIndent(raw, indent)
			}
			blanks = 0
			continue
		}
		if !inSection {
			inSection = criteriaHeading.MatchString(line)
			continue
		}
		if !inItem && markdownHeading.MatchString(line) {
			break
		}
		if line == "" {
			paragraph = false
			blanks++
			continue
		}
		if match := criterionLine.FindStringSubmatch(line); !inItem && match != nil {
			n, err := strconv.Atoi(match[1])
			if err != nil || n != len(criteria)+1 {
				return nil
			}
			criteria = append(criteria, match[2])
			indent = markdownColumn(line[:len(line)-len(match[2])], padding)
			paragraph = true
		} else if inItem || paragraph {
			// Markdown permits unindented continuation of a paragraph
			// until a blank line or another block starts.
			criteria[len(criteria)-1] += strings.Repeat("\n", blanks+1) + stripListIndent(raw, min(indent, padding))
			paragraph = true
		}
		blanks = 0
	}
	return criteria
}

// stripListIndent removes list indentation, retaining any unconsumed
// whitespace. If the boundary splits a tab, its remaining columns are spaces.
func stripListIndent(line string, indent int) string {
	var offset, column int
	for column < indent {
		column = markdownColumn(line[offset:offset+1], column)
		offset++
	}
	return strings.Repeat(" ", column-indent) + line[offset:]
}

// markdownColumn measures indentation with Markdown's four-column tab stops.
func markdownColumn(prefix string, column int) int {
	for _, ch := range prefix {
		if ch == '\t' {
			column += 4 - column%4
		} else {
			column++
		}
	}
	return column
}

func (p Plan) validateCriteria() error {
	if len(p.Tasks) == 0 && NumberedCriteria(p.Body) == 0 {
		return fmt.Errorf("%s needs an Acceptance criteria section with a numbered list starting at 1", p.Title)
	}
	for _, task := range p.Tasks {
		if NumberedCriteria(task.Body) == 0 {
			return fmt.Errorf("%s needs an Acceptance criteria section with a numbered list starting at 1", task.Title)
		}
	}
	return nil
}
