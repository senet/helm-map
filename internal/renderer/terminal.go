package renderer

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/senet/helm-map/internal/engine/graph"
	"golang.org/x/term"
)

// TerminalRenderer outputs an ANSI-coloured tree to stdout.
type TerminalRenderer struct {
	opts Options
}

// ANSI colour codes.
const (
	colorCyan    = "\033[36m"
	colorGreen   = "\033[32m"
	colorYellow  = "\033[33m"
	colorMagenta = "\033[35m"
	colorDim     = "\033[2m"
	colorReset   = "\033[0m"
	colorBold    = "\033[1m"
)

func (r *TerminalRenderer) isTTY() bool {
	if r.opts.NoColor {
		return false
	}
	return term.IsTerminal(int(os.Stdout.Fd()))
}

func (r *TerminalRenderer) color(code, text string) string {
	if !r.isTTY() {
		return text
	}
	return code + text + colorReset
}

// Render produces a tree-formatted byte output of the graph.
func (r *TerminalRenderer) Render(g *graph.Graph) ([]byte, error) {
	var buf bytes.Buffer
	roots := g.Roots()
	for _, root := range roots {
		r.renderNode(&buf, g, root, "", true, true)
	}
	return buf.Bytes(), nil
}

func (r *TerminalRenderer) renderNode(buf *bytes.Buffer, g *graph.Graph, n graph.Node, prefix string, isLast bool, isRoot bool) {
	label := r.formatNode(n)
	annotation := r.formatAnnotation(n)

	if isRoot {
		fmt.Fprintf(buf, "%s%s\n", label, annotation)
	} else {
		connector := "├── "
		if isLast {
			connector = "└── "
		}
		fmt.Fprintf(buf, "%s%s%s%s\n", prefix, connector, label, annotation)
	}

	children := g.Children(n.ID)
	var childPrefix string
	if isRoot {
		childPrefix = ""
	} else if isLast {
		childPrefix = prefix + "    "
	} else {
		childPrefix = prefix + "│   "
	}

	for i, child := range children {
		r.renderNode(buf, g, child, childPrefix, i == len(children)-1, false)
	}
}

func (r *TerminalRenderer) formatNode(n graph.Node) string {
	switch n.Kind {
	case graph.NodeChart:
		label := fmt.Sprintf("%s (Chart %s)", sanitizeTerminal(n.Name), sanitizeTerminal(n.Version))
		if n.Optional {
			return r.color(colorDim, label)
		}
		return r.color(colorCyan, label)
	case graph.NodeRelease:
		label := fmt.Sprintf("%s (Release, %s)", sanitizeTerminal(n.Name), sanitizeTerminal(n.Namespace))
		return r.color(colorGreen, label)
	case graph.NodeK8sResource:
		label := sanitizeTerminal(n.Name)
		return r.color(colorYellow, label)
	case graph.NodeImage:
		return r.color(colorMagenta, sanitizeTerminal(n.Name))
	default:
		return sanitizeTerminal(n.Name)
	}
}

func (r *TerminalRenderer) formatAnnotation(n graph.Node) string {
	var parts []string
	if n.Condition != "" {
		parts = append(parts, fmt.Sprintf("[%s]", sanitizeTerminal(n.Condition)))
	}
	if len(n.Tags) > 0 {
		tags := make([]string, len(n.Tags))
		for i, tag := range n.Tags {
			tags[i] = sanitizeTerminal(tag)
		}
		parts = append(parts, fmt.Sprintf("[tags: %s]", strings.Join(tags, ", ")))
	}
	if len(parts) == 0 {
		return ""
	}
	ann := "  " + strings.Join(parts, " ")
	if r.isTTY() {
		return colorDim + ann + colorReset
	}
	return ann
}

// sanitizeTerminal prevents untrusted chart metadata from executing terminal
// control sequences or rewriting the tree layout.
func sanitizeTerminal(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
			continue
		}
		if r <= 0xff {
			fmt.Fprintf(&b, `\\x%02X`, r)
		} else {
			fmt.Fprintf(&b, `\\u%04X`, r)
		}
	}
	return b.String()
}
