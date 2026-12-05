package renderer

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/senet/helm-map/internal/engine/graph"
)

func TestIsSupportedFormat(t *testing.T) {
	for _, f := range []Format{FormatTerminal, FormatDOT, FormatSVG, FormatJSON} {
		if !IsSupportedFormat(f) {
			t.Errorf("expected %q to be supported", f)
		}
	}
	if IsSupportedFormat(Format("yaml")) {
		t.Error("expected yaml to be unsupported")
	}
}

func TestNew_ReturnsRendererForEachFormat(t *testing.T) {
	cases := map[Format]any{
		FormatTerminal: &TerminalRenderer{},
		FormatJSON:     &JSONRenderer{},
		FormatDOT:      &DotRenderer{},
		FormatSVG:      &SvgRenderer{},
		Format("???"):  &TerminalRenderer{},
	}
	for f, want := range cases {
		got := New(f, Options{})
		if got == nil {
			t.Fatalf("New(%q) returned nil", f)
		}
		switch want.(type) {
		case *TerminalRenderer:
			if _, ok := got.(*TerminalRenderer); !ok {
				t.Errorf("New(%q) = %T, want *TerminalRenderer", f, got)
			}
		case *JSONRenderer:
			if _, ok := got.(*JSONRenderer); !ok {
				t.Errorf("New(%q) = %T, want *JSONRenderer", f, got)
			}
		case *DotRenderer:
			if _, ok := got.(*DotRenderer); !ok {
				t.Errorf("New(%q) = %T, want *DotRenderer", f, got)
			}
		case *SvgRenderer:
			if _, ok := got.(*SvgRenderer); !ok {
				t.Errorf("New(%q) = %T, want *SvgRenderer", f, got)
			}
		}
	}
}

func TestJSONRenderer_EmptyGraphUsesEmptyArrays(t *testing.T) {
	out, err := (&JSONRenderer{}).Render(&graph.Graph{})
	if err != nil {
		t.Fatalf("render error: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if string(decoded["nodes"]) != "[]" {
		t.Errorf("expected nodes to be an empty array, got %s", decoded["nodes"])
	}
	if string(decoded["edges"]) != "[]" {
		t.Errorf("expected edges to be an empty array, got %s", decoded["edges"])
	}
}

func TestDotNodeLabel_Variants(t *testing.T) {
	cases := []struct {
		name string
		node graph.Node
		want string
	}{
		{"chart with version", graph.Node{Kind: graph.NodeChart, Name: "api", Version: "1.2.3"}, "api\n1.2.3"},
		{"chart without version", graph.Node{Kind: graph.NodeChart, Name: "api"}, "api"},
		{"release with namespace", graph.Node{Kind: graph.NodeRelease, Name: "web", Namespace: "prod"}, "web\n[Release:prod]"},
		{"release without namespace", graph.Node{Kind: graph.NodeRelease, Name: "web"}, "web\n[Release]"},
		{"k8s resource", graph.Node{Kind: graph.NodeK8sResource, Name: "Deployment/web"}, "Deployment/web"},
		{"image", graph.Node{Kind: graph.NodeImage, Name: "nginx:1.25"}, "nginx:1.25"},
		{"unknown kind", graph.Node{Kind: graph.NodeKind("Weird"), Name: "thing"}, "thing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dotNodeLabel(tc.node); got != tc.want {
				t.Errorf("dotNodeLabel() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDOTRenderer_UnknownKindAndOptionalBorder(t *testing.T) {
	g := &graph.Graph{
		Nodes: []graph.Node{
			{ID: "weird", Kind: graph.NodeKind("Weird"), Name: "thing"},
			{ID: "opt", Kind: graph.NodeChart, Name: "optional", Optional: true},
		},
	}
	out, err := (&DotRenderer{}).Render(g)
	if err != nil {
		t.Fatalf("render error: %v", err)
	}
	dot := string(out)
	if !strings.Contains(dot, "#eeeeee") {
		t.Error("expected default fill colour for unknown node kind")
	}
	if !strings.Contains(dot, "#aaaaaa") {
		t.Error("expected optional node to use the muted border colour")
	}
}

func TestDotQuote_EscapesSpecialCharacters(t *testing.T) {
	got := dotQuote(`a\b"c` + "\nd")
	want := `"a\\b\"c\nd"`
	if got != want {
		t.Errorf("dotQuote() = %q, want %q", got, want)
	}
}

func TestDotSafeIdent(t *testing.T) {
	if got := dotSafeIdent("prod/us-east.1"); got != "prod_us_east_1" {
		t.Errorf("dotSafeIdent() = %q", got)
	}
}

func TestTerminalFormatNode_Variants(t *testing.T) {
	r := &TerminalRenderer{opts: Options{NoColor: true}}
	cases := []struct {
		name string
		node graph.Node
		want string
	}{
		{"chart optional", graph.Node{Kind: graph.NodeChart, Name: "dep", Version: "1.0.0", Optional: true}, "dep (Chart 1.0.0)"},
		{"chart required", graph.Node{Kind: graph.NodeChart, Name: "root", Version: "2.0.0"}, "root (Chart 2.0.0)"},
		{"release", graph.Node{Kind: graph.NodeRelease, Name: "web", Namespace: "prod"}, "web (Release, prod)"},
		{"resource", graph.Node{Kind: graph.NodeK8sResource, Name: "Service/web"}, "Service/web"},
		{"image", graph.Node{Kind: graph.NodeImage, Name: "nginx:1.25"}, "nginx:1.25"},
		{"unknown", graph.Node{Kind: graph.NodeKind("Weird"), Name: "thing"}, "thing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := r.formatNode(tc.node); got != tc.want {
				t.Errorf("formatNode() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTerminalIsTTY_NoColor(t *testing.T) {
	r := &TerminalRenderer{opts: Options{NoColor: true}}
	if r.isTTY() {
		t.Error("expected isTTY false when NoColor is set")
	}
	if got := r.color(colorCyan, "x"); got != "x" {
		t.Errorf("expected colour to be disabled, got %q", got)
	}
}

func TestSanitizeTerminal_EscapesControlCharacters(t *testing.T) {
	cases := map[string]string{
		"a\x00b":   `a\\x00b`,
		"x\ny":     `x\\x0Ay`,
		"\x1b[31m": `\\x1B[31m`,
	}
	for in, want := range cases {
		if got := sanitizeTerminal(in); got != want {
			t.Errorf("sanitizeTerminal(%q) = %q, want %q", in, got, want)
		}
	}
}
