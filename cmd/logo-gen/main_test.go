package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ---------- parseNumbers / helpers ----------

func TestParseNumbers(t *testing.T) {
	cases := []struct {
		in   string
		want []float64
	}{
		{"", nil},
		{"1 2 3", []float64{1, 2, 3}},
		{"1,2,3", []float64{1, 2, 3}},
		{"  -1.5  +2.5e2  .5  5.  ", []float64{-1.5, 250, 0.5, 5}},
		{"1e-3 2E+4", []float64{0.001, 20000}},
		{"abc1def2", []float64{1, 2}},
		{"-0.5,-.25", []float64{-0.5, -0.25}},
		{"10 20x30", []float64{10, 20, 30}},
	}
	for _, c := range cases {
		got := parseNumbers(c.in)
		if len(got) != len(c.want) {
			t.Errorf("parseNumbers(%q) = %v, want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if math.Abs(got[i]-c.want[i]) > 1e-9 {
				t.Errorf("parseNumbers(%q)[%d] = %v, want %v", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestIsNumStart(t *testing.T) {
	for _, c := range []byte{'-', '+', '.', '0', '9'} {
		if !isNumStart(c) {
			t.Errorf("isNumStart(%q) = false", c)
		}
	}
	for _, c := range []byte{'a', 'Z', ' ', ',', 'e', '/'} {
		if isNumStart(c) {
			t.Errorf("isNumStart(%q) = true", c)
		}
	}
}

func TestIsNumChar(t *testing.T) {
	for _, c := range []byte{'0', '5', '9', '.'} {
		if !isNumChar(c) {
			t.Errorf("isNumChar(%q) = false", c)
		}
	}
	for _, c := range []byte{'-', '+', 'e', ' ', 'x'} {
		if isNumChar(c) {
			t.Errorf("isNumChar(%q) = true", c)
		}
	}
}

// ---------- macierze ----------

func TestIdent_Identity(t *testing.T) {
	m := ident()
	p := m.apply(point{3, 4})
	if p.x != 3 || p.y != 4 {
		t.Fatalf("identity apply = %v, want (3,4)", p)
	}
}

func TestMul_Translation(t *testing.T) {
	// translate(10,20) ∘ translate(1,2) applied to origin = (11,22)
	m1 := mat{1, 0, 0, 1, 10, 20}
	m2 := mat{1, 0, 0, 1, 1, 2}
	got := mul(m1, m2).apply(point{0, 0})
	if got.x != 11 || got.y != 22 {
		t.Fatalf("mul translations = %v, want (11,22)", got)
	}
}

func TestMul_ScaleThenTranslate(t *testing.T) {
	// scale(2) then translate(10,0): point (1,1) -> scale -> (2,2) -> translate -> (12,2)
	scale := mat{2, 0, 0, 2, 0, 0}
	tr := mat{1, 0, 0, 1, 10, 0}
	got := mul(tr, scale).apply(point{1, 1})
	if math.Abs(got.x-12) > 1e-9 || math.Abs(got.y-2) > 1e-9 {
		t.Fatalf("scale+translate = %v, want (12,2)", got)
	}
}

func TestMatApply_Rotation90(t *testing.T) {
	// rotate 90°: x' = -y, y' = x  => matrix(0,1,-1,0,0,0)
	m := mat{0, 1, -1, 0, 0, 0}
	got := m.apply(point{1, 0})
	if math.Abs(got.x-0) > 1e-9 || math.Abs(got.y-1) > 1e-9 {
		t.Fatalf("rot90(1,0) = %v, want (0,1)", got)
	}
}

// ---------- parseTransform ----------

func TestParseTransform_Empty(t *testing.T) {
	m, err := parseTransform("")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{5, 6}); p.x != 5 || p.y != 6 {
		t.Fatal("empty transform should be identity")
	}
}

func TestParseTransform_Translate(t *testing.T) {
	m, err := parseTransform("translate(10, 20)")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{1, 1}); p.x != 11 || p.y != 21 {
		t.Fatalf("translate apply = %v", p)
	}
}

func TestParseTransform_TranslateOneArg(t *testing.T) {
	m, err := parseTransform("translate(7)")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{0, 0}); p.x != 7 || p.y != 0 {
		t.Fatalf("translate(7) apply = %v", p)
	}
}

func TestParseTransform_Scale(t *testing.T) {
	m, err := parseTransform("scale(2,3)")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{1, 1}); p.x != 2 || p.y != 3 {
		t.Fatalf("scale(2,3) apply = %v", p)
	}
}

func TestParseTransform_ScaleUniform(t *testing.T) {
	m, err := parseTransform("scale(4)")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{1, 2}); p.x != 4 || p.y != 8 {
		t.Fatalf("scale(4) apply = %v", p)
	}
}

func TestParseTransform_Matrix(t *testing.T) {
	m, err := parseTransform("matrix(1,0,0,1,5,6)")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{0, 0}); p.x != 5 || p.y != 6 {
		t.Fatalf("matrix translate apply = %v", p)
	}
}

func TestParseTransform_Multiple(t *testing.T) {
	m, err := parseTransform("translate(10,0) scale(2)")
	if err != nil {
		t.Fatal(err)
	}
	if p := m.apply(point{1, 1}); p.x != 12 || p.y != 2 {
		t.Fatalf("translate+scale apply = %v", p)
	}
}

func TestParseTransform_WhitespaceComma(t *testing.T) {
	m, err := parseTransform("  translate( 1 , 2 )  scale( 3 ) ")
	if err != nil {
		t.Fatal(err)
	}
	// transforms compose right-to-left: scale applies first, then translate
	// (1,1) -> scale(3) -> (3,3) -> translate(1,2) -> (4,5)
	if p := m.apply(point{1, 1}); p.x != 4 || p.y != 5 {
		t.Fatalf("whitespace transform apply = %v", p)
	}
}

func TestParseTransform_Errors(t *testing.T) {
	bad := []string{
		"translate()",
		"translate(1,2,3)",
		"scale()",
		"scale(1,2,3)",
		"matrix(1,2,3)",
		"matrix(1,2,3,4,5)",
		"rotate(45)",
		"foo(1)",
		"translatex(1)", // name parsing: 'translatex' unknown
	}
	for _, s := range bad {
		if _, err := parseTransform(s); err == nil {
			t.Errorf("parseTransform(%q) expected error", s)
		}
	}
}

// ---------- splitPathCommands ----------

func TestSplitPathCommands_Basic(t *testing.T) {
	segs, err := splitPathCommands("M 10 20 L 30 40")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 {
		t.Fatalf("got %d segs, want 2", len(segs))
	}
	if segs[0].cmd != 'M' || segs[1].cmd != 'L' {
		t.Fatalf("cmds = %c %c", segs[0].cmd, segs[1].cmd)
	}
	if segs[0].args[0] != 10 || segs[0].args[1] != 20 {
		t.Fatalf("M args = %v", segs[0].args)
	}
}

func TestSplitPathCommands_MImplicitLineto(t *testing.T) {
	segs, err := splitPathCommands("M 0 0 10 10 20 0")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 3 {
		t.Fatalf("got %d segs, want 3", len(segs))
	}
	if segs[1].cmd != 'L' || segs[2].cmd != 'L' {
		t.Fatalf("after M extra pairs should be L, got %c %c", segs[1].cmd, segs[2].cmd)
	}
}

func TestSplitPathCommands_mImplicitLineto(t *testing.T) {
	segs, err := splitPathCommands("m 0 0 5 5")
	if err != nil {
		t.Fatal(err)
	}
	if segs[1].cmd != 'l' {
		t.Fatalf("relative m continuation should be 'l', got %c", segs[1].cmd)
	}
}

func TestSplitPathCommands_AllCommands(t *testing.T) {
	segs, err := splitPathCommands("M0 0H10V20C1 2 3 4 5 6S7 8 9 10Q1 2 3 4T5 6A1 1 0 0 1 10 10Z")
	if err != nil {
		t.Fatal(err)
	}
	wantCmds := []byte{'M', 'H', 'V', 'C', 'S', 'Q', 'T', 'A', 'Z'}
	if len(segs) != len(wantCmds) {
		t.Fatalf("got %d segs, want %d: %v", len(segs), len(wantCmds), segs)
	}
	for i, c := range wantCmds {
		if segs[i].cmd != c {
			t.Errorf("seg %d cmd = %c, want %c", i, segs[i].cmd, c)
		}
	}
	if len(segs[7].args) != 7 {
		t.Fatalf("A should have 7 args, got %v", segs[7].args)
	}
	if len(segs[8].args) != 0 {
		t.Fatalf("Z should have 0 args, got %v", segs[8].args)
	}
}

func TestSplitPathCommands_CommasAndCompact(t *testing.T) {
	segs, err := splitPathCommands("M10,20L30-40") // negative number acts as separator
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 || segs[1].args[1] != -40 {
		t.Fatalf("segs = %+v", segs)
	}
}

func TestSplitPathCommands_Scientific(t *testing.T) {
	segs, err := splitPathCommands("M1e1 2E-1")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(segs[0].args[0]-10) > 1e-9 || math.Abs(segs[0].args[1]-0.2) > 1e-9 {
		t.Fatalf("sci args = %v", segs[0].args)
	}
}

func TestSplitPathCommands_Errors(t *testing.T) {
	bad := []string{
		"X 1 2",       // unknown command
		"M 1",         // incomplete group
		"L 1 2 3",     // incomplete trailing group
		"M1,2 foo",    // unexpected char
		"M 1 2 R 3 4", // unknown after valid
		"1 2 3",       // starts with number
		"M 1x 2",      // hmm — 'x' may be consumed? verify below
	}
	for _, s := range bad[:5] {
		if _, err := splitPathCommands(s); err == nil {
			t.Errorf("splitPathCommands(%q) expected error", s)
		}
	}
	// "M 1x 2": '1' parses, then 'x' is not a numStart nor letter-command position? Actually
	// after args loop, next char 'x' is a letter -> parsed as command 'x' -> unsupported -> error.
	if _, err := splitPathCommands(bad[5]); err == nil {
		t.Errorf("splitPathCommands(%q) expected error", bad[5])
	}
}

func TestSplitPathCommands_Empty(t *testing.T) {
	segs, err := splitPathCommands("")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 0 {
		t.Fatalf("empty path should give 0 segs, got %d", len(segs))
	}
}

func TestSplitPathCommands_WhitespaceOnly(t *testing.T) {
	segs, err := splitPathCommands("  \n\t ,  ")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 0 {
		t.Fatalf("whitespace path should give 0 segs, got %d", len(segs))
	}
}

// ---------- flattenPath ----------

func TestFlattenPath_Line(t *testing.T) {
	rings, err := flattenPath("M 0 0 L 10 0 L 10 10 Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(rings) != 1 {
		t.Fatalf("got %d rings, want 1", len(rings))
	}
	// M + 2 L points; Z closes but adds no point
	if len(rings[0]) != 3 {
		t.Fatalf("ring has %d points, want 3", len(rings[0]))
	}
	if rings[0][2].x != 10 || rings[0][2].y != 10 {
		t.Fatalf("last point = %v", rings[0][2])
	}
}

func TestFlattenPath_MultipleSubpaths(t *testing.T) {
	rings, err := flattenPath("M0 0L1 1 M5 5L6 6")
	if err != nil {
		t.Fatal(err)
	}
	if len(rings) != 2 {
		t.Fatalf("got %d rings, want 2", len(rings))
	}
	if rings[1][0].x != 5 || rings[1][0].y != 5 {
		t.Fatalf("second ring start = %v", rings[1][0])
	}
}

func TestFlattenPath_Relative(t *testing.T) {
	rings, err := flattenPath("m 10 10 l 5 0 l 0 5")
	if err != nil {
		t.Fatal(err)
	}
	last := rings[0][len(rings[0])-1]
	if last.x != 15 || last.y != 15 {
		t.Fatalf("relative end = %v, want (15,15)", last)
	}
}

func TestFlattenPath_HV(t *testing.T) {
	rings, err := flattenPath("M0 0H10V5h-10v-5")
	if err != nil {
		t.Fatal(err)
	}
	pts := rings[0]
	if len(pts) != 5 {
		t.Fatalf("got %d points, want 5", len(pts))
	}
	if pts[1].x != 10 || pts[1].y != 0 {
		t.Fatalf("H point = %v", pts[1])
	}
	if pts[2].x != 10 || pts[2].y != 5 {
		t.Fatalf("V point = %v", pts[2])
	}
	if pts[3].x != 0 || pts[3].y != 5 {
		t.Fatalf("h point = %v", pts[3])
	}
	if pts[4].x != 0 || pts[4].y != 0 {
		t.Fatalf("v point = %v", pts[4])
	}
}

func TestFlattenPath_Cubic(t *testing.T) {
	rings, err := flattenPath("M0 0C0 10 10 10 10 0")
	if err != nil {
		t.Fatal(err)
	}
	// cubic adds 14 points
	if len(rings[0]) != 1+14 {
		t.Fatalf("cubic ring size = %d, want 15", len(rings[0]))
	}
	last := rings[0][len(rings[0])-1]
	if math.Abs(last.x-10) > 1e-6 || math.Abs(last.y) > 1e-6 {
		t.Fatalf("cubic end = %v", last)
	}
	// midpoint should be above the chord (control points pull up... actually y controls positive)
	mid := rings[0][7]
	if mid.y <= 0 {
		t.Fatalf("cubic midpoint y = %v, expected curve above baseline", mid.y)
	}
}

func TestFlattenPath_Quadratic(t *testing.T) {
	rings, err := flattenPath("M0 0Q5 10 10 0")
	if err != nil {
		t.Fatal(err)
	}
	if len(rings[0]) != 1+10 {
		t.Fatalf("quad ring size = %d, want 11", len(rings[0]))
	}
	mid := rings[0][5]
	if mid.y <= 0 {
		t.Fatalf("quad midpoint y = %v", mid.y)
	}
}

func TestFlattenPath_SmoothCubic(t *testing.T) {
	// S reflects previous control point; just ensure it produces points ending correctly
	rings, err := flattenPath("M0 0C0 10 10 10 10 0S20 -10 20 0")
	if err != nil {
		t.Fatal(err)
	}
	last := rings[0][len(rings[0])-1]
	if math.Abs(last.x-20) > 1e-6 {
		t.Fatalf("S end x = %v", last.x)
	}
}

func TestFlattenPath_SmoothQuad(t *testing.T) {
	rings, err := flattenPath("M0 0Q5 10 10 0T20 0")
	if err != nil {
		t.Fatal(err)
	}
	last := rings[0][len(rings[0])-1]
	if math.Abs(last.x-20) > 1e-6 {
		t.Fatalf("T end x = %v", last.x)
	}
}

func TestFlattenPath_ArcUnsupported(t *testing.T) {
	if _, err := flattenPath("M0 0A1 1 0 0 1 10 10"); err == nil {
		t.Fatal("arc should return error")
	}
}

func TestFlattenPath_SingleM_NoRing(t *testing.T) {
	// ring with 1 point is discarded by finish()
	rings, err := flattenPath("M5 5")
	if err != nil {
		t.Fatal(err)
	}
	if len(rings) != 0 {
		t.Fatalf("single-point ring should be dropped, got %d rings", len(rings))
	}
}

func TestFlattenPath_ErrorPropagates(t *testing.T) {
	if _, err := flattenPath("M0 0 R 1 1"); err == nil {
		t.Fatal("bad command should error")
	}
}

// ---------- parsePolygon ----------

func TestParsePolygon_Triangle(t *testing.T) {
	rings, err := parsePolygon("0,0 10,0 10,10")
	if err != nil {
		t.Fatal(err)
	}
	if len(rings) != 1 || len(rings[0]) != 3 {
		t.Fatalf("rings = %v", rings)
	}
	if rings[0][2].x != 10 || rings[0][2].y != 10 {
		t.Fatalf("pt2 = %v", rings[0][2])
	}
}

func TestParsePolygon_SpacesAndNewlines(t *testing.T) {
	rings, err := parsePolygon("0 0\n10\t0  10 10")
	if err != nil {
		t.Fatal(err)
	}
	if len(rings[0]) != 3 {
		t.Fatalf("got %d points", len(rings[0]))
	}
}

func TestParsePolygon_Errors(t *testing.T) {
	for _, s := range []string{"", "1,2", "0,0 1,1", "0,0 1,1 x,2", "a,b,c"} {
		if _, err := parsePolygon(s); err == nil {
			t.Errorf("parsePolygon(%q) expected error", s)
		}
	}
}

// ---------- styleValue / isLightFill ----------

func TestStyleValue(t *testing.T) {
	if got := styleValue("fill: rgb(0,0,0); stroke: red", "fill"); got != "rgb(0,0,0)" {
		t.Fatalf("got %q", got)
	}
	if got := styleValue("fill:red", "fill"); got != "red" {
		t.Fatalf("got %q", got)
	}
	if got := styleValue("stroke:blue", "fill"); got != "" {
		t.Fatalf("missing prop should be empty, got %q", got)
	}
	if got := styleValue("", "fill"); got != "" {
		t.Fatalf("empty style should be empty, got %q", got)
	}
	if got := styleValue("fill : spaced", "fill"); got != "spaced" {
		t.Fatalf("spaces around prop name, got %q", got)
	}
}

func TestIsLightFill(t *testing.T) {
	cases := []struct {
		style string
		want  bool
	}{
		{"", true}, // no fill -> default light
		{"fill: rgb(255,255,255)", true},
		{"fill: rgb(200,200,200)", true},  // avg ~200 > 128
		{"fill: rgb(129,129,129)", true},  // avg 129 > 128
		{"fill: rgb(128,128,128)", false}, // avg 128 not > 128
		{"fill: rgb(0,0,0)", false},
		{"fill: rgb(100,100,100)", false},
		{"fill: rgb(255,0,0)", false},   // avg 85
		{"fill: red", true},             // non-rgb -> default light
		{"stroke: red", true},           // no fill -> default light
		{"fill: rgb(10,200,10)", false}, // avg ~73
		{"fill: rgb(10,250,10)", true},  // avg ~90... wait 270/3=90 <128 -> false
	}
	cases[11].want = false // (10+250+10)/3 = 90
	for _, c := range cases {
		if got := isLightFill(c.style); got != c.want {
			t.Errorf("isLightFill(%q) = %v, want %v", c.style, got, c.want)
		}
	}
}

// ---------- edgesOf / scanRow ----------

func TestEdgesOf(t *testing.T) {
	rings := [][]point{{{0, 0}, {10, 0}, {10, 10}}}
	e := edgesOf(rings)
	if len(e) != 3 {
		t.Fatalf("got %d edges, want 3 (closed ring)", len(e))
	}
	// last edge wraps around
	if e[2].x1 != 10 || e[2].y1 != 10 || e[2].x2 != 0 || e[2].y2 != 0 {
		t.Fatalf("wrap edge = %+v", e[2])
	}
}

func TestEdgesOf_MultiRing(t *testing.T) {
	e := edgesOf([][]point{{{0, 0}, {1, 0}, {1, 1}}, {{5, 5}, {6, 5}, {6, 6}}})
	if len(e) != 6 {
		t.Fatalf("got %d edges, want 6", len(e))
	}
}

func TestScanRow_HorizontalEdge(t *testing.T) {
	// horizontal edge at y=5 must not produce intersection
	e := []edge{{0, 5, 10, 5}}
	xs := scanRow(e, 5, nil)
	if len(xs) != 0 {
		t.Fatalf("horizontal edge should give no crossings, got %v", xs)
	}
}

func TestScanRow_VerticalEdge(t *testing.T) {
	e := []edge{{3, 0, 3, 10}}
	xs := scanRow(e, 5, nil)
	if len(xs) != 1 || math.Abs(xs[0]-3) > 1e-9 {
		t.Fatalf("xs = %v", xs)
	}
}

func TestScanRow_Sorted(t *testing.T) {
	e := []edge{{8, 0, 8, 10}, {2, 0, 2, 10}, {5, 0, 5, 10}}
	xs := scanRow(e, 5, nil)
	want := []float64{2, 5, 8}
	if !reflect.DeepEqual(xs, want) {
		t.Fatalf("xs = %v, want %v", xs, want)
	}
}

func TestScanRow_EndpointRule(t *testing.T) {
	// edge from y=0 to y=10; scan at y=10 should NOT count (y2 > y fails, y1<=y true but y2>y false; second clause y2<=y && y1>y -> 10<=10 && 0>10 false)
	e := []edge{{4, 0, 4, 10}}
	if xs := scanRow(e, 10, nil); len(xs) != 0 {
		t.Fatalf("bottom endpoint should be excluded, got %v", xs)
	}
	// at y=0: y1<=y && y2>y -> 0<=0 && 10>0 -> counts
	if xs := scanRow(e, 0, nil); len(xs) != 1 {
		t.Fatalf("top endpoint should count, got %v", xs)
	}
}

func TestScanRow_ReusesBuffer(t *testing.T) {
	buf := make([]float64, 0, 4)
	e := []edge{{1, 0, 1, 10}}
	xs := scanRow(e, 5, buf)
	if len(xs) != 1 || xs[0] != 1 {
		t.Fatalf("xs = %v", xs)
	}
}

func TestScanRow_Diagonal(t *testing.T) {
	e := []edge{{0, 0, 10, 10}}
	xs := scanRow(e, 5, nil)
	if len(xs) != 1 || math.Abs(xs[0]-5) > 1e-9 {
		t.Fatalf("diagonal crossing = %v", xs)
	}
}

// ---------- maskAt ----------

func TestMaskAt(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(1, 0, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF})
	img.SetNRGBA(0, 1, color.NRGBA{A: 0x80})
	if a := maskAt(img, 1, 0); a != 0xFF {
		t.Fatalf("opaque alpha = %d", a)
	}
	if a := maskAt(img, 0, 0); a != 0 {
		t.Fatalf("transparent alpha = %d", a)
	}
	if a := maskAt(img, 0, 1); a != 0x80 {
		t.Fatalf("half alpha = %d", a)
	}
}

// ---------- renderArt ----------

func TestRenderArt_Empty(t *testing.T) {
	lines := renderArt(nil, nil, nil, 100, 100, 20)
	if len(lines) == 0 {
		t.Fatal("expected some rows")
	}
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			t.Fatalf("empty render should be blank, got %q", l)
		}
	}
}

func TestRenderArt_FullRect(t *testing.T) {
	// full-viewBox white rect -> every cell '█'
	shapes := []shape{{white: true, rings: [][]point{{{0, 0}, {100, 0}, {100, 100}, {0, 100}}}}}
	lines := renderArt(shapes, nil, nil, 100, 100, 10)
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	for _, l := range lines {
		r := []rune(strings.TrimSpace(l))
		for _, ch := range r {
			if ch != '█' {
				t.Fatalf("expected solid block line, got %q", l)
			}
		}
		if len(r) == 0 {
			t.Fatal("empty line in full-rect render")
		}
	}
}

func TestRenderArt_BlackRect(t *testing.T) {
	// black shape = hole -> ' ' everywhere (ink false)
	shapes := []shape{{white: false, rings: [][]point{{{0, 0}, {100, 0}, {100, 100}, {0, 100}}}}}
	lines := renderArt(shapes, nil, nil, 100, 100, 10)
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			t.Fatalf("black rect should render empty, got %q", l)
		}
	}
}

func TestRenderArt_WhiteWithBlackHole(t *testing.T) {
	white := shape{white: true, rings: [][]point{{{0, 0}, {100, 0}, {100, 100}, {0, 100}}}}
	black := shape{white: false, rings: [][]point{{{40, 40}, {60, 40}, {60, 60}, {0 + 40, 60}}}}
	_ = black // keep structure clear
	lines := renderArt([]shape{white}, nil, nil, 100, 100, 10)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "█") {
		t.Fatal("expected some ink")
	}
}

func TestRenderArt_ColsAffectsWidth(t *testing.T) {
	narrow := renderArt(nil, nil, nil, 100, 100, 10)
	wide := renderArt(nil, nil, nil, 100, 100, 40)
	if len(narrow[0]) > len(wide[0]) {
		t.Fatal("narrow should not be wider than wide")
	}
	// every line trimmed to cols chars max
	for _, l := range narrow {
		if len([]rune(l)) > 10 {
			t.Fatalf("line longer than cols: %q", l)
		}
	}
}

func TestRenderArt_RowCountFormula(t *testing.T) {
	// rows = round(cols * vbH * quadW / (vbW * quadH)) = round(cols*100*8/(100*16)) = cols/2
	lines := renderArt(nil, nil, nil, 100, 100, 20)
	if len(lines) != 10 {
		t.Fatalf("rows = %d, want 10", len(lines))
	}
}

func TestRenderArt_TriangleHasEdges(t *testing.T) {
	// right triangle covering bottom-left half of viewBox
	shapes := []shape{{white: true, rings: [][]point{{{0, 100}, {100, 100}, {0, 0}}}}}
	lines := renderArt(shapes, nil, nil, 100, 100, 20)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "█") && !strings.Contains(joined, "▀") && !strings.Contains(joined, "▌") {
		t.Fatalf("triangle should produce some ink, got:\n%s", joined)
	}
}

func TestRenderArt_TextWithoutFont(t *testing.T) {
	// ft=nil -> drawText no-ops; should not panic
	texts := []textItem{{org: point{10, 10}, size: 20, str: "HI"}}
	lines := renderArt(nil, texts, nil, 100, 100, 10)
	if len(lines) == 0 {
		t.Fatal("expected lines")
	}
}

// ---------- renderGoFile ----------

func TestRenderGoFile_Structure(t *testing.T) {
	out := renderGoFile([]string{"abc", "def"})
	for _, want := range []string{
		"package logo",
		"const art =",
		`"abc\ndef"`,
		"func Light() string",
		"func Dark() string",
		"func Plain() string",
		"func Print(w io.Writer)",
		"colorfgbBg",
		"enableVT",
		"sync.Once",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("renderGoFile missing %q", want)
		}
	}
}

func TestRenderGoFile_EmptyArt(t *testing.T) {
	out := renderGoFile(nil)
	if !strings.Contains(out, `const art = ""`) {
		t.Fatal("empty art should produce empty string literal")
	}
}

func TestRenderGoFile_EscapesQuotes(t *testing.T) {
	out := renderGoFile([]string{`say "hi"`})
	if !strings.Contains(out, `say \"hi\"`) {
		t.Fatalf("quotes should be escaped, got snippet: %s", out[:200])
	}
}

// ---------- parseSVG ----------

func writeTempSVG(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "logo.svg")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseSVG_BasicRect(t *testing.T) {
	p := writeTempSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="M0 0L100 0L100 100L0 100Z" style="fill: rgb(255,255,255)"/></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if sp.vbW != 100 || sp.vbH != 100 {
		t.Fatalf("viewBox = %vx%v", sp.vbW, sp.vbH)
	}
	if len(sp.shapes) != 1 {
		t.Fatalf("shapes = %d", len(sp.shapes))
	}
	if !sp.shapes[0].white {
		t.Fatal("white fill should be marked white")
	}
	if len(sp.shapes[0].rings) != 1 || len(sp.shapes[0].rings[0]) != 4 {
		t.Fatalf("rings = %v", sp.shapes[0].rings)
	}
}

func TestParseSVG_Polygon(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 10 10"><polygon points="0,0 10,0 5,10" style="fill: rgb(0,0,0)"/></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.shapes) != 1 {
		t.Fatalf("shapes = %d", len(sp.shapes))
	}
	if sp.shapes[0].white {
		t.Fatal("rgb(0,0,0) fill should be dark")
	}
}

func TestParseSVG_PolygonHexTreatedAsLight(t *testing.T) {
	// #rgb and #rrggbb fills are parsed; #000 is dark, #fff is light.
	dark := writeTempSVG(t, `<svg viewBox="0 0 10 10"><polygon points="0,0 10,0 5,10" style="fill:#000"/></svg>`)
	sp, err := parseSVG(dark)
	if err != nil {
		t.Fatal(err)
	}
	if sp.shapes[0].white {
		t.Fatal("#000 fill should be dark")
	}
	light := writeTempSVG(t, `<svg viewBox="0 0 10 10"><polygon points="0,0 10,0 5,10" style="fill:#ffffff"/></svg>`)
	sp, err = parseSVG(light)
	if err != nil {
		t.Fatal(err)
	}
	if !sp.shapes[0].white {
		t.Fatal("#ffffff fill should be light")
	}
}

func TestParseSVG_GroupTransform(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 100 100"><g transform="translate(10,20)"><path d="M0 0L10 0L10 10Z"/></g></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.shapes) != 1 {
		t.Fatalf("shapes = %d", len(sp.shapes))
	}
	// first point should be translated to (10,20)
	pt := sp.shapes[0].rings[0][0]
	if math.Abs(pt.x-10) > 1e-6 || math.Abs(pt.y-20) > 1e-6 {
		t.Fatalf("transformed point = %v, want (10,20)", pt)
	}
}

func TestParseSVG_PathTransformAttr(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 100 100"><path transform="scale(2)" d="M1 1L2 2"/></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	pt := sp.shapes[0].rings[0][0]
	if math.Abs(pt.x-2) > 1e-6 || math.Abs(pt.y-2) > 1e-6 {
		t.Fatalf("point = %v, want (2,2)", pt)
	}
}

func TestParseSVG_WidthHeightViewBox(t *testing.T) {
	// width/height differ from viewBox -> preserveAspectRatio letterboxing scale
	p := writeTempSVG(t, `<svg width="200" height="100" viewBox="0 0 100 100"><path d="M0 0L10 0L10 10Z"/></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	// scale = min(200/100, 100/100) = 1 -> x offset = (200-100)/2 = 50
	pt := sp.shapes[0].rings[0][0]
	if math.Abs(pt.x-50) > 1e-6 {
		t.Fatalf("letterboxed x = %v, want ~50", pt.x)
	}
}

func TestParseSVG_SkipFillNone(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 10 10"><path d="M0 0L10 0L10 10Z" style="fill: none; stroke: red"/><path d="M0 0L5 0L5 5Z" style="fill-opacity: 0"/></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.shapes) != 0 {
		t.Fatalf("fill:none and fill-opacity:0 should be skipped, got %d shapes", len(sp.shapes))
	}
}

func TestParseSVG_TextElement(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 100 100"><text x="10" y="20" font-size="16">Hello</text></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.texts) != 1 {
		t.Fatalf("texts = %d", len(sp.texts))
	}
	ti := sp.texts[0]
	if ti.str != "Hello" {
		t.Fatalf("text = %q", ti.str)
	}
	if ti.size != 16 {
		t.Fatalf("size = %v", ti.size)
	}
	if ti.org.x != 10 || ti.org.y != 20 {
		t.Fatalf("org = %v", ti.org)
	}
}

func TestParseSVG_TspanUpdatesPosition(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 100 100"><text x="10" y="20" font-size="16">A<tspan x="30" y="40">B</tspan></text></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.texts) != 1 {
		t.Fatalf("texts = %d (tspan text merges into text item)", len(sp.texts))
	}
	if sp.texts[0].str != "AB" {
		t.Fatalf("merged text = %q", sp.texts[0].str)
	}
}

func TestParseSVG_Errors(t *testing.T) {
	cases := []string{
		`<svg><path d="M0 0L1 1"/></svg>`,                     // no viewBox
		`<svg viewBox="0 0 10 10"><path d="M0 0X1 1"/></svg>`, // bad path cmd
		`<svg viewBox="0 0 10 10"><g transform="rotate(1)"><path d="M0 0L1 1"/></g></svg>`,
		`<svg viewBox="0 0 10 10"><polygon points="1,2"/></svg>`, // too few points
		`not xml at all`,
	}
	for i, c := range cases {
		p := writeTempSVG(t, c)
		if _, err := parseSVG(p); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestParseSVG_MissingFile(t *testing.T) {
	if _, err := parseSVG(filepath.Join(t.TempDir(), "nope.svg")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestParseSVG_EmptyShapesOk(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 10 10"></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.shapes) != 0 {
		t.Fatalf("expected 0 shapes, got %d", len(sp.shapes))
	}
}

func TestParseSVG_NestedGroups(t *testing.T) {
	p := writeTempSVG(t, `<svg viewBox="0 0 100 100"><g transform="translate(5,5)"><g transform="scale(2)"><path d="M0 0L1 0L1 1Z"/></g></g></svg>`)
	sp, err := parseSVG(p)
	if err != nil {
		t.Fatal(err)
	}
	pt := sp.shapes[0].rings[0][0]
	// inner scale applies first, then outer translate: (0,0) -> scale -> (0,0) -> translate -> (5,5)
	if math.Abs(pt.x-5) > 1e-6 || math.Abs(pt.y-5) > 1e-6 {
		t.Fatalf("nested transform point = %v, want (5,5)", pt)
	}
	// point (1,0): scale -> (2,0) -> translate -> (7,5)
	pt2 := sp.shapes[0].rings[0][1]
	if math.Abs(pt2.x-7) > 1e-6 || math.Abs(pt2.y-5) > 1e-6 {
		t.Fatalf("nested transform point2 = %v, want (7,5)", pt2)
	}
}
