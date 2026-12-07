package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Format kinds.
const (
	KindAuto = "auto"
	KindJSON = "JSON"
	KindXML  = "XML"
	KindYAML = "YAML"
)

// FormatText pretty-prints s as the given kind (or detects it). The leading
// indentation of the first line is kept as a prefix for every output line,
// and a trailing newline is kept if the input had one.
func FormatText(s, kind string, indentWidth int) (string, string, error) {
	if strings.TrimSpace(s) == "" {
		return "", kind, errors.New("nothing to format")
	}
	prefix := leadingWS(firstNonBlankLine(s))
	trailingNL := strings.HasSuffix(s, "\n")
	body := strings.TrimSpace(s)
	indent := strings.Repeat(" ", indentWidth)

	var out string
	var err error
	switch kind {
	case KindJSON:
		out, err = formatJSON(body, indent)
	case KindXML:
		out, err = formatXML(body, indent)
	case KindYAML:
		out, err = formatYAML(dedent(s), indentWidth)
	default:
		out, kind, err = formatAuto(s, body, indent, indentWidth)
	}
	if err != nil {
		return "", kind, err
	}
	out = strings.TrimRight(out, "\n")
	if prefix != "" {
		lines := strings.Split(out, "\n")
		for i, l := range lines {
			if l != "" {
				lines[i] = prefix + l
			}
		}
		out = strings.Join(lines, "\n")
	}
	if trailingNL {
		out += "\n"
	}
	return out, kind, nil
}

// MinifyJSON compacts JSON onto one line.
func MinifyJSON(s string) (string, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(strings.TrimSpace(s))); err != nil {
		return "", jsonErr(err)
	}
	out := buf.String()
	if strings.HasSuffix(s, "\n") {
		out += "\n"
	}
	return leadingWS(firstNonBlankLine(s)) + out, nil
}

func formatAuto(raw, body, indent string, indentWidth int) (string, string, error) {
	switch body[0] {
	case '{', '[':
		out, err := formatJSON(body, indent)
		if err == nil {
			return out, KindJSON, nil
		}
		// maybe YAML flow style
		if yout, yerr := formatYAML(dedent(raw), indentWidth); yerr == nil {
			return yout, KindYAML, nil
		}
		return "", KindJSON, err
	case '<':
		out, err := formatXML(body, indent)
		return out, KindXML, err
	}
	out, err := formatYAML(dedent(raw), indentWidth)
	if err != nil {
		return "", KindAuto, errors.New("not recognised as JSON, XML or YAML")
	}
	return out, KindYAML, nil
}

// DetectKind guesses the format of s without formatting it.
func DetectKind(s string) string {
	body := strings.TrimSpace(s)
	if body == "" {
		return ""
	}
	switch body[0] {
	case '{', '[':
		if json.Valid([]byte(body)) {
			return KindJSON
		}
	case '<':
		if _, err := parseXML(body); err == nil {
			return KindXML
		}
		return ""
	}
	if looksLikeYAML(body) {
		return KindYAML
	}
	return ""
}

// ---------- JSON ----------

func formatJSON(s, indent string) (string, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(s), "", indent); err != nil {
		return "", jsonErr(err)
	}
	return buf.String(), nil
}

func jsonErr(err error) error {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		return fmt.Errorf("JSON: %v (at byte %d)", se, se.Offset)
	}
	return fmt.Errorf("JSON: %v", err)
}

// ---------- XML ----------

type xnodeKind int

const (
	xElem xnodeKind = iota
	xText
	xComment
	xProcInst
	xDirective
)

type xnode struct {
	kind     xnodeKind
	start    xml.StartElement
	text     string
	children []*xnode
}

func xname(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

func parseXML(s string) ([]*xnode, error) {
	d := xml.NewDecoder(strings.NewReader(s))
	d.Strict = true
	root := &xnode{kind: xElem}
	stack := []*xnode{root}
	elems := 0
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			line, _ := d.InputPos()
			return nil, fmt.Errorf("XML: %v (line %d)", stripXMLPrefix(err), line)
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{kind: xElem, start: t.Copy()}
			top.children = append(top.children, n)
			stack = append(stack, n)
			elems++
		case xml.EndElement:
			if len(stack) == 1 {
				return nil, fmt.Errorf("XML: unexpected </%s>", xname(t.Name))
			}
			if xname(top.start.Name) != xname(t.Name) {
				return nil, fmt.Errorf("XML: <%s> closed by </%s>", xname(top.start.Name), xname(t.Name))
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			txt := strings.TrimSpace(string(t))
			if txt != "" {
				if len(stack) == 1 {
					return nil, errors.New("XML: text outside the root element")
				}
				top.children = append(top.children, &xnode{kind: xText, text: txt})
			}
		case xml.Comment:
			top.children = append(top.children, &xnode{kind: xComment, text: string(t)})
		case xml.ProcInst:
			top.children = append(top.children, &xnode{kind: xProcInst, text: t.Target + " " + strings.TrimSpace(string(t.Inst))})
		case xml.Directive:
			top.children = append(top.children, &xnode{kind: xDirective, text: string(t)})
		}
	}
	if len(stack) > 1 {
		return nil, fmt.Errorf("XML: <%s> is never closed", xname(stack[len(stack)-1].start.Name))
	}
	if elems == 0 {
		return nil, errors.New("XML: no elements found")
	}
	return root.children, nil
}

func stripXMLPrefix(err error) string {
	return strings.TrimPrefix(err.Error(), "XML syntax error on line ")
}

func formatXML(s, indent string) (string, error) {
	nodes, err := parseXML(s)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, n := range nodes {
		writeXML(&b, n, 0, indent)
	}
	return b.String(), nil
}

func escXML(s string, attr bool) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			if attr {
				b.WriteString("&quot;")
			} else {
				b.WriteRune(r)
			}
		case '\n':
			if attr {
				b.WriteString("&#xA;")
			} else {
				b.WriteRune(r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func writeXML(b *strings.Builder, n *xnode, depth int, indent string) {
	pad := strings.Repeat(indent, depth)
	switch n.kind {
	case xText:
		b.WriteString(pad + escXML(n.text, false) + "\n")
	case xComment:
		b.WriteString(pad + "<!--" + n.text + "-->\n")
	case xProcInst:
		b.WriteString(pad + "<?" + strings.TrimSpace(n.text) + "?>\n")
	case xDirective:
		b.WriteString(pad + "<!" + n.text + ">\n")
	case xElem:
		name := xname(n.start.Name)
		b.WriteString(pad + "<" + name)
		for _, a := range n.start.Attr {
			b.WriteString(" " + xname(a.Name) + `="` + escXML(a.Value, true) + `"`)
		}
		switch {
		case len(n.children) == 0:
			b.WriteString("/>\n")
		case len(n.children) == 1 && n.children[0].kind == xText && !strings.Contains(n.children[0].text, "\n"):
			b.WriteString(">" + escXML(n.children[0].text, false) + "</" + name + ">\n")
		default:
			b.WriteString(">\n")
			for _, c := range n.children {
				writeXML(b, c, depth+1, indent)
			}
			b.WriteString(pad + "</" + name + ">\n")
		}
	}
}

// ---------- YAML ----------

func formatYAML(s string, indentWidth int) (string, error) {
	dec := yaml.NewDecoder(strings.NewReader(s))
	var docs []*yaml.Node
	for {
		var n yaml.Node
		err := dec.Decode(&n)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("YAML: %v", strings.TrimPrefix(err.Error(), "yaml: "))
		}
		docs = append(docs, &n)
	}
	if len(docs) == 0 {
		return "", errors.New("YAML: empty document")
	}
	for _, d := range docs {
		content := d
		if d.Kind == yaml.DocumentNode && len(d.Content) > 0 {
			content = d.Content[0]
		}
		if content.Kind != yaml.MappingNode && content.Kind != yaml.SequenceNode {
			return "", errors.New("YAML: not a mapping or list")
		}
		clearFlow(d)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(indentWidth)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			return "", fmt.Errorf("YAML: %v", err)
		}
	}
	enc.Close()
	return buf.String(), nil
}

func clearFlow(n *yaml.Node) {
	n.Style &^= yaml.FlowStyle
	for _, c := range n.Content {
		clearFlow(c)
	}
}

// looksLikeYAML is a cheap heuristic used for highlighting and detection:
// every non-blank, non-comment line must look like "key: value", "- item",
// or be indented continuation, and there must be at least one key or item.
func looksLikeYAML(s string) bool {
	lines := strings.Split(s, "\n")
	hits := 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || t == "---" || t == "..." {
			continue
		}
		if strings.HasPrefix(t, "- ") || t == "-" {
			hits++
			continue
		}
		if i := strings.Index(t, ":"); i > 0 && (i == len(t)-1 || t[i+1] == ' ') && isYAMLKey(t[:i]) {
			hits++
			continue
		}
		if len(l) > 0 && (l[0] == ' ' || l[0] == '\t') {
			continue // continuation
		}
		return false
	}
	return hits >= 2
}

func isYAMLKey(k string) bool {
	if strings.HasPrefix(k, "- ") {
		k = strings.TrimSpace(k[2:])
	}
	if len(k) >= 2 && (k[0] == '"' || k[0] == '\'') && k[len(k)-1] == k[0] {
		return true
	}
	for _, r := range k {
		if !(r == '_' || r == '-' || r == '.' || r == '/' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return k != ""
}

// ---------- helpers ----------

func firstNonBlankLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	return ""
}

func leadingWS(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// dedent removes the common leading whitespace of the first line from all lines.
func dedent(s string) string {
	prefix := leadingWS(firstNonBlankLine(s))
	if prefix == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, prefix)
	}
	return strings.Join(lines, "\n")
}
