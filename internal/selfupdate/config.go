package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const hiddenValue = "(hidden)"

var secretKey = regexp.MustCompile(`(?i)(token|secret|password|passwd|api_?key|credential|ntfy_url)`)

// ReadConfig is Mark's config with what is secret taken out.
func (m *Mark) ReadConfig() (string, error) {
	doc, err := m.load()
	if err != nil {
		return "", err
	}
	redact(doc, false)
	return encode(doc)
}

func (m *Mark) load() (*yaml.Node, error) {
	raw, err := os.ReadFile(m.Config)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the config is not a list of settings")
	}
	return &doc, nil
}

func encode(doc *yaml.Node) (string, error) {
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	err := e.Encode(doc)
	return b.String(), err
}

// redact hides secret values, and all a connection sends as headers or env.
func redact(n *yaml.Node, all bool) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			redact(n.Content[i+1], all || secretKey.MatchString(k) || k == "headers" || k == "env")
		}
	case yaml.ScalarNode:
		if all && n.Value != "" {
			n.Value, n.Tag, n.Style = hiddenValue, "!!str", 0
		}
	default:
		for _, c := range n.Content {
			redact(c, all)
		}
	}
	if all { // an old value left in a comment
		n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	}
}

// Sensitive reports whether a setting decides who Mark obeys or what it may do.
// Changing one needs the owner's code.
func Sensitive(path string) bool {
	switch top, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(path)), "."); top {
	case "terminal", "voice", "desktop", "chat", "contacts", "default_project":
		return false
	}
	return true
}

func find(n *yaml.Node, key string) int {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// swapLine writes a plain value over another in the text itself; "" when it
// takes more than that.
func swapLine(raw string, parent, old, v *yaml.Node, value string) string {
	block := yaml.LiteralStyle | yaml.FoldedStyle
	if old.Kind != yaml.ScalarNode || v.Kind != yaml.ScalarNode || parent.Style&yaml.FlowStyle != 0 ||
		(old.Style|v.Style)&block != 0 || strings.ContainsAny(old.Value+value, "\r\n") || old.Line == 0 {
		return ""
	}
	lines := strings.Split(raw, "\n")
	l := []rune(strings.TrimRight(lines[old.Line-1], "\r"))
	if old.Column < 1 || old.Column-1 > len(l) {
		return ""
	}
	end := lines[old.Line-1][len(string(l)):]
	out := strings.TrimRight(string(l[:old.Column-1]), " ") + " " + value
	if old.LineComment != "" && v.LineComment == "" {
		out += " " + old.LineComment
	}
	lines[old.Line-1] = out + end
	next := strings.Join(lines, "\n")
	var check yaml.Node
	if yaml.Unmarshal([]byte(next), &check) != nil {
		return ""
	}
	return next
}

// SetConfig changes one setting (a dotted path, as terminal.shell) to a value
// written in YAML; an empty one removes it. The config is only replaced if Mark
// accepts it, and what there was stays beside it.
func (m *Mark) SetConfig(ctx context.Context, path, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := os.ReadFile(m.Config)
	if err != nil {
		return err
	}
	doc, err := m.load()
	if err != nil {
		return err
	}
	line := "" // the whole file with one line changed, when that is all it takes
	keys := strings.Split(strings.TrimSpace(path), ".")
	n := doc.Content[0]
	for i, k := range keys {
		if k == "" {
			return fmt.Errorf("%q is not a setting", path)
		}
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("%s holds no settings: change it as a whole", strings.Join(keys[:i], "."))
		}
		at := find(n, k)
		if i < len(keys)-1 {
			if at < 0 {
				if strings.TrimSpace(value) == "" {
					return fmt.Errorf("%s is not set", path)
				}
				n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
				at = len(n.Content) - 2
			}
			next := n.Content[at+1]
			if next.Kind == yaml.ScalarNode && next.Value == "" { // a section with nothing in it
				*next = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			}
			n = next
			continue
		}
		if strings.TrimSpace(value) == "" {
			if at < 0 {
				return fmt.Errorf("%s is not set", path)
			}
			n.Content = append(n.Content[:at], n.Content[at+2:]...)
			break
		}
		if strings.Contains(value, hiddenValue) {
			return errors.New("that value has hidden parts; the owner changes it in the file")
		}
		var v yaml.Node
		if err := yaml.Unmarshal([]byte(value), &v); err != nil || len(v.Content) == 0 {
			return fmt.Errorf("the value is not valid YAML: %v", err)
		}
		if at < 0 {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, v.Content[0])
			break
		}
		line = swapLine(string(raw), n, n.Content[at+1], v.Content[0], strings.TrimSpace(value))
		v.Content[0].LineComment = n.Content[at+1].LineComment
		n.Content[at+1] = v.Content[0]
	}
	out, err := encode(doc)
	if err != nil {
		return err
	}
	if line != "" {
		out = line // keeps the file as its owner laid it out
	}
	// Beside the real one, for what a config names relative to itself.
	next := m.Config + ".new"
	if err := os.WriteFile(next, []byte(out), 0o600); err != nil {
		return err
	}
	if err := m.check(ctx, m.Exe(), next); err != nil {
		_ = os.Remove(next)
		return err
	}
	return m.replace(m.Config, next)
}
