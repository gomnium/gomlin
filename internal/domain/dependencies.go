package domain

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// IssuePlan is the scheduling contract written by ticket authors or planner skills.
type IssuePlan struct {
	Execution string       `yaml:"execution"`
	DependsOn []Dependency `yaml:"depends_on"`
}

type Dependency struct {
	Issue         string `yaml:"issue" json:"issue"`
	RequiredState string `yaml:"required_state" json:"required_state"`
}

var issueReference = regexp.MustCompile(`^(([A-Za-z0-9_-][A-Za-z0-9_.-]*/)+[A-Za-z0-9_-][A-Za-z0-9_.-]*)?#([1-9][0-9]*)$`)
var planKey = regexp.MustCompile(`(?m)^gomlin[ \t]*:`)

func (d Dependency) Reference() (string, int64, error) {
	m := issueReference.FindStringSubmatch(d.Issue)
	if m == nil {
		return "", 0, fmt.Errorf("invalid dependency %q; use #123 or group/project#123", d.Issue)
	}
	id, err := strconv.ParseInt(m[3], 10, 64)
	return m[1], id, err
}

// ReadIssuePlan recognizes a single fenced YAML declaration in an issue description.
// Ordinary prose, related links and examples inside longer fences carry no authority.
func ReadIssuePlan(body string) (*IssuePlan, error) {
	var plan *IssuePlan
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if len(line) < 3 || (line[0] != '`' && line[0] != '~') {
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, line[:1]))
		if n < 3 {
			continue
		}
		fence, lang := line[:n], strings.TrimSpace(line[n:])
		start := i + 1
		i = start
		for ; i < len(lines); i++ {
			end := strings.TrimSpace(lines[i])
			if len(end) >= n && strings.Trim(end, fence[:1]) == "" {
				break
			}
		}
		if lang != "yaml" && lang != "yml" {
			continue
		}
		block := strings.Join(lines[start:i], "\n")
		if !planKey.MatchString(block) {
			continue
		}
		if plan != nil || i == len(lines) {
			return nil, errors.New("expected one closed gomlin YAML block")
		}
		var doc struct {
			Gomlin *IssuePlan `yaml:"gomlin"`
		}
		dec := yaml.NewDecoder(strings.NewReader(block))
		dec.KnownFields(true)
		if err := dec.Decode(&doc); err != nil {
			return nil, fmt.Errorf("invalid gomlin YAML: %w", err)
		}
		if dec.Decode(new(any)) != io.EOF {
			return nil, errors.New("expected a single gomlin YAML document")
		}
		plan = doc.Gomlin
		if plan == nil || (plan.Execution != "executable" && plan.Execution != "tracking") {
			return nil, errors.New("gomlin.execution must be executable or tracking")
		}
		for _, d := range plan.DependsOn {
			if _, _, err := d.Reference(); err != nil {
				return nil, err
			}
			if d.RequiredState != "closed" && d.RequiredState != "merged" {
				return nil, fmt.Errorf("dependency %s requires required_state closed or merged", d.Issue)
			}
		}
	}
	return plan, nil
}
