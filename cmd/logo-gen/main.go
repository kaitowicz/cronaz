// Command logo-gen renderuje assets/cli-logo.svg do sztuki Braille'a na terminal
// i zapisuje gotowy wynik do internal/logo/logo.go.
//
// Użycie (z katalogu głównego repo):
//
//	go run ./cmd/logo-gen -in assets/cli-logo.svg -dark-ink -style braille -cols 42
//
// Generator nie jest uruchamiany przy buildzie cronaz — odpala się ręcznie
// po każdej zmianie logo.svg.
package main

import (
	"encoding/xml"
	"flag"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// --- geometria ---

type point struct{ x, y float64 }

// mat to macierz 2D [a b c d e f]: x' = a*x + c*y + e, y' = b*x + d*y + f.
type mat [6]float64

func ident() mat { return mat{1, 0, 0, 1, 0, 0} }

// mul zwraca złożenie m1∘m2 (najpierw m2, potem m1).
func mul(m1, m2 mat) mat {
	return mat{
		m1[0]*m2[0] + m1[2]*m2[1],
		m1[1]*m2[0] + m1[3]*m2[1],
		m1[0]*m2[2] + m1[2]*m2[3],
		m1[1]*m2[2] + m1[3]*m2[3],
		m1[0]*m2[4] + m1[2]*m2[5] + m1[4],
		m1[1]*m2[4] + m1[3]*m2[5] + m1[5],
	}
}

func (m mat) apply(p point) point {
	return point{m[0]*p.x + m[2]*p.y + m[4], m[1]*p.x + m[3]*p.y + m[5]}
}

func parseNumbers(s string) []float64 {
	var out []float64
	i := 0
	for i < len(s) {
		for i < len(s) && !isNumStart(s[i]) {
			i++
		}
		start := i
		if i < len(s) && (s[i] == '-' || s[i] == '+') {
			i++
		}
		for i < len(s) && isNumChar(s[i]) {
			i++
		}
		if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
			j := i + 1
			if j < len(s) && (s[j] == '-' || s[j] == '+') {
				j++
			}
			k := j
			for k < len(s) && s[k] >= '0' && s[k] <= '9' {
				k++
			}
			if k > j {
				i = k
			}
		}
		if i > start {
			if v, err := strconv.ParseFloat(s[start:i], 64); err == nil {
				out = append(out, v)
			}
		}
	}
	return out
}

func isNumStart(c byte) bool {
	return c == '-' || c == '+' || c == '.' || (c >= '0' && c <= '9')
}

func isNumChar(c byte) bool {
	return (c >= '0' && c <= '9') || c == '.'
}

// parseTransform parsuje atrybut transform="..." (matrix, translate, scale).
func parseTransform(s string) (mat, error) {
	m := ident()
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == ',' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && isLetter(s[i]) {
			i++
		}
		name := s[start:i]
		for i < len(s) && s[i] != '(' {
			i++
		}
		if i >= len(s) || s[i] != '(' {
			return m, fmt.Errorf("zły transform %q", s)
		}
		i++
		depth := 1
		argStart := i
		for i < len(s) && depth > 0 {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				depth--
			}
			i++
		}
		args := parseNumbers(s[argStart : i-1])
		var fm mat
		switch name {
		case "matrix":
			if len(args) != 6 {
				return m, fmt.Errorf("matrix oczekuje 6 liczb, ma %d", len(args))
			}
			fm = mat{args[0], args[1], args[2], args[3], args[4], args[5]}
		case "translate":
			if len(args) < 1 || len(args) > 2 {
				return m, fmt.Errorf("translate oczekuje 1-2 liczb")
			}
			y := 0.0
			if len(args) == 2 {
				y = args[1]
			}
			fm = mat{1, 0, 0, 1, args[0], y}
		case "scale":
			if len(args) < 1 || len(args) > 2 {
				return m, fmt.Errorf("scale oczekuje 1-2 liczb")
			}
			sy := args[0]
			if len(args) == 2 {
				sy = args[1]
			}
			fm = mat{args[0], 0, 0, sy, 0, 0}
		default:
			return m, fmt.Errorf("nieobsługiwany transform %q", name)
		}
		m = mul(m, fm)
	}
	return m, nil
}

func isLetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// --- parser path commands ---

// pathSeg to jedna komenda path z listą argumentów.
type pathSeg struct {
	cmd  byte
	args []float64
}

// splitPathCommands tokenizuje atrybut d na komendy z argumentami.
func splitPathCommands(d string) ([]pathSeg, error) {
	var segs []pathSeg
	i := 0
	nums := func() ([]float64, error) {
		var out []float64
		for {
			for i < len(d) && (d[i] == ' ' || d[i] == ',' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r') {
				i++
			}
			if i >= len(d) || !isNumStart(d[i]) {
				break
			}
			start := i
			if d[i] == '-' || d[i] == '+' {
				i++
			}
			for i < len(d) && isNumChar(d[i]) {
				i++
			}
			if i < len(d) && (d[i] == 'e' || d[i] == 'E') {
				j := i + 1
				if j < len(d) && (d[j] == '-' || d[j] == '+') {
					j++
				}
				k := j
				for k < len(d) && d[k] >= '0' && d[k] <= '9' {
					k++
				}
				if k > j {
					i = k
				}
			}
			v, err := strconv.ParseFloat(d[start:i], 64)
			if err != nil {
				return nil, fmt.Errorf("zła liczba %q w path", d[start:i])
			}
			out = append(out, v)
		}
		return out, nil
	}

	arity := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'A': 7, 'Z': 0}
	for i < len(d) {
		for i < len(d) && (d[i] == ' ' || d[i] == ',' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r') {
			i++
		}
		if i >= len(d) {
			break
		}
		if isLetter(d[i]) {
			c := d[i]
			i++
			up := c
			if c >= 'a' && c <= 'z' {
				up = c - 'a' + 'A'
			}
			n, ok := arity[up]
			if !ok {
				return nil, fmt.Errorf("nieobsługiwana komenda path %q", c)
			}
			for {
				args, err := nums()
				if err != nil {
					return nil, err
				}
				if len(args) == 0 {
					if up == 'Z' {
						segs = append(segs, pathSeg{cmd: c})
					}
					break
				}
				// powtarzanie parametrów co arity; po M kolejne pary = L
				for len(args) >= n && n > 0 {
					segs = append(segs, pathSeg{cmd: c, args: args[:n]})
					args = args[n:]
					if up == 'M' {
						c = map[bool]byte{true: 'l', false: 'L'}[c >= 'a' && c <= 'z']
						up = 'L'
					}
				}
				if len(args) > 0 {
					return nil, fmt.Errorf("niepełna grupa argumentów dla %q", c)
				}
				// kontynuuj, jeśli następny token to liczba
				save := i
				for i < len(d) && (d[i] == ' ' || d[i] == ',' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r') {
					i++
				}
				if i >= len(d) || !isNumStart(d[i]) {
					i = save
					break
				}
			}
			continue
		}
		return nil, fmt.Errorf("nieoczekiwany znak %q w path", d[i])
	}
	return segs, nil
}

// flattenPath zamienia path na pierścienie punktów (krzywe spłaszczone).
func flattenPath(d string) ([][]point, error) {
	segs, err := splitPathCommands(d)
	if err != nil {
		return nil, err
	}
	var rings [][]point
	var ring []point
	cx, cy := 0.0, 0.0
	sx, sy := 0.0, 0.0
	var c2, q point
	haveC2, haveQ := false, false

	finish := func() {
		if len(ring) > 1 {
			rings = append(rings, ring)
		}
		ring = nil
	}
	line := func(x, y float64) {
		cx, cy = x, y
		ring = append(ring, point{x, y})
		haveC2, haveQ = false, false
	}
	cubic := func(x1, y1, x2, y2, x, y float64) {
		const n = 14
		px, py := cx, cy
		for i := 1; i <= n; i++ {
			t := float64(i) / n
			u := 1 - t
			xi := u*u*u*px + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x
			yi := u*u*u*py + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y
			cx, cy = xi, yi
			ring = append(ring, point{xi, yi})
		}
		c2 = point{x2, y2}
		haveC2 = true
		haveQ = false
	}
	quad := func(x1, y1, x, y float64) {
		const n = 10
		px, py := cx, cy
		for i := 1; i <= n; i++ {
			t := float64(i) / n
			u := 1 - t
			xi := u*u*px + 2*u*t*x1 + t*t*x
			yi := u*u*py + 2*u*t*y1 + t*t*y
			cx, cy = xi, yi
			ring = append(ring, point{xi, yi})
		}
		q = point{x1, y1}
		haveQ = true
		haveC2 = false
	}

	for _, s := range segs {
		rel := s.cmd >= 'a' && s.cmd <= 'z'
		up := s.cmd
		if rel {
			up = s.cmd - 'a' + 'A'
		}
		ax := func(i int) float64 {
			v := s.args[i]
			if rel {
				v += cx
			}
			return v
		}
		ay := func(i int) float64 {
			v := s.args[i+1]
			if rel {
				v += cy
			}
			return v
		}
		switch up {
		case 'M':
			finish()
			x, y := ax(0), ay(0)
			ring = []point{{x, y}}
			cx, cy = x, y
			sx, sy = x, y
			haveC2, haveQ = false, false
		case 'L':
			line(ax(0), ay(0))
		case 'H':
			x := s.args[0]
			if rel {
				x += cx
			}
			line(x, cy)
		case 'V':
			y := s.args[0]
			if rel {
				y += cy
			}
			line(cx, y)
		case 'C':
			cubic(ax(0), ay(0), ax(2), ay(2), ax(4), ay(4))
		case 'S':
			x1, y1 := cx, cy
			if haveC2 {
				x1, y1 = 2*cx-c2.x, 2*cy-c2.y
			}
			cubic(x1, y1, ax(0), ay(0), ax(2), ay(2))
		case 'Q':
			quad(ax(0), ay(0), ax(2), ay(2))
		case 'T':
			x1, y1 := cx, cy
			if haveQ {
				x1, y1 = 2*cx-q.x, 2*cy-q.y
			}
			quad(x1, y1, ax(0), ay(0))
		case 'A':
			return nil, fmt.Errorf("łuki (A) nie są obsługiwane")
		case 'Z':
			cx, cy = sx, sy
			finish()
		}
	}
	finish()
	return rings, nil
}

// --- parsowanie SVG ---

type shape struct {
	white bool
	rings [][]point
}

// textItem to tekst SVG (<text>/<tspan>) ztransformowany do współrzędnych
// viewBox: org to początek linii bazowej, size to wyskość em w jednostkach SVG.
type textItem struct {
	org  point
	size float64
	str  string
}

// textParse to stan parsowania bieżącego elementu <text>.
type textParse struct {
	m    mat
	size float64
	x, y float64
	str  strings.Builder
}

type svgParser struct {
	shapes []shape
	texts  []textItem
	vbX    float64
	vbY    float64
	vbW    float64
	vbH    float64
	hadWH  bool
}

func parseSVG(path string) (*svgParser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	p := &svgParser{}
	var stack []mat
	var skipDepth int
	var inText *textParse

	dec := xml.NewDecoder(f)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.CharData:
			if inText != nil {
				inText.str.Write(t)
			}
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			switch t.Name.Local {
			case "svg":
				stack = append(stack, ident())
				var w, h, vbX, vbY, vbW, vbH float64
				var hasW, hasH, hasVB bool
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "width":
						w, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
						hasW = true
					case "height":
						h, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
						hasH = true
					case "viewBox":
						n := parseNumbers(a.Value)
						if len(n) == 4 {
							vbX, vbY, vbW, vbH = n[0], n[1], n[2], n[3]
							hasVB = true
						}
					}
				}
				if hasVB {
					p.vbX, p.vbY = vbX, vbY
					p.vbW, p.vbH = vbW, vbH
					if hasW && hasH {
						p.vbW, p.vbH = w, h
						p.hadWH = true
					}
					if hasW && hasH && (w != vbW || h != vbH || vbX != 0 || vbY != 0) {
						sx := w / vbW
						sy := h / vbH
						s := sx
						if sy < sx {
							s = sy
						}
						vm := mat{s, 0, 0, s, (w-vbW*s)/2 - vbX*s, (h-vbH*s)/2 - vbY*s}
						stack[len(stack)-1] = mul(stack[len(stack)-1], vm)
					}
				}
			case "g":
				parent := ident()
				if len(stack) > 0 {
					parent = stack[len(stack)-1]
				}
				m := parent
				for _, a := range t.Attr {
					if a.Name.Local == "transform" {
						tm, err := parseTransform(a.Value)
						if err != nil {
							return nil, fmt.Errorf("%s: %w", path, err)
						}
						m = mul(parent, tm)
					}
				}
				stack = append(stack, m)
			case "path", "polygon":
				if len(stack) == 0 {
					continue
				}
				m := stack[len(stack)-1]
				var d string
				var pointsAttr string
				style := ""
				skip := false
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "d":
						d = a.Value
					case "points":
						pointsAttr = a.Value
					case "style":
						style = a.Value
					case "transform":
						tm, err := parseTransform(a.Value)
						if err != nil {
							return nil, fmt.Errorf("%s: %w", path, err)
						}
						m = mul(m, tm)
					}
				}
				if strings.Contains(style, "fill-opacity: 0") || strings.Contains(style, "fill-opacity:0") ||
					strings.Contains(style, "fill: none") {
					skip = true
				}
				if !skip {
					var rings [][]point
					var err error
					if t.Name.Local == "path" {
						rings, err = flattenPath(d)
					} else {
						rings, err = parsePolygon(pointsAttr)
					}
					if err != nil {
						return nil, fmt.Errorf("%s: %s: %w", path, t.Name.Local, err)
					}
					for i := range rings {
						for j := range rings[i] {
							rings[i][j] = m.apply(rings[i][j])
						}
					}
					if len(rings) > 0 {
						p.shapes = append(p.shapes, shape{white: isLightFill(style), rings: rings})
					}
				}
			case "tspan":
				if inText != nil {
					for _, a := range t.Attr {
						switch a.Name.Local {
						case "x":
							inText.x, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
						case "y":
							inText.y, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
						}
					}
				}
			case "text":
				tp := &textParse{m: ident(), size: 16, x: 0, y: 0}
				if len(stack) > 0 {
					tp.m = stack[len(stack)-1]
				}
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "x":
						tp.x, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
					case "y":
						tp.y, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
					case "font-size":
						tp.size, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
					case "style":
						if v := styleValue(a.Value, "font-size"); v != "" {
							tp.size, _ = strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
						}
					case "transform":
						tm, err := parseTransform(a.Value)
						if err != nil {
							return nil, fmt.Errorf("%s: %w", path, err)
						}
						tp.m = mul(tp.m, tm)
					}
				}
				inText = tp
			}
		case xml.EndElement:
			if inText != nil && t.Name.Local == "text" {
				str := strings.TrimSpace(inText.str.String())
				if str != "" && inText.size > 0 {
					scale := math.Hypot(inText.m[0], inText.m[1])
					p.texts = append(p.texts, textItem{
						org:  inText.m.apply(point{inText.x, inText.y}),
						size: inText.size * scale,
						str:  str,
					})
				}
				inText = nil
				continue
			}
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			switch t.Name.Local {
			case "svg", "g":
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	if p.vbW == 0 || p.vbH == 0 {
		return nil, fmt.Errorf("%s: brak viewBox", path)
	}
	// Przesuń geometrię do początku viewBoxa (0,0), żeby renderer mógł
	// zakładać, że obszar rysowania zaczyna się w zerze.
	if !p.hadWH && (p.vbX != 0 || p.vbY != 0) {
		for si := range p.shapes {
			for ri := range p.shapes[si].rings {
				for pi := range p.shapes[si].rings[ri] {
					p.shapes[si].rings[ri][pi].x -= p.vbX
					p.shapes[si].rings[ri][pi].y -= p.vbY
				}
			}
		}
		for ti := range p.texts {
			p.texts[ti].org.x -= p.vbX
			p.texts[ti].org.y -= p.vbY
		}
	}
	return p, nil
}

// parsePolygon parsuje atrybut points="x,y x,y ...".
func parsePolygon(s string) ([][]point, error) {
	var ring []point
	var cur []float64
	flush := func() {
		if len(cur) >= 2 {
			ring = append(ring, point{cur[0], cur[1]})
		}
		cur = cur[:0]
	}
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r'
	}) {
		v, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			return nil, fmt.Errorf("zła liczba %q w polygon", tok)
		}
		cur = append(cur, v)
		if len(cur) == 2 {
			flush()
		}
	}
	flush()
	if len(ring) < 3 {
		return nil, fmt.Errorf("polygon ma za mało punktów")
	}
	return [][]point{ring}, nil
}

// styleValue wyciąga wartość właściwości z atrybutu style="k:v;...".
func styleValue(style, prop string) string {
	for _, decl := range strings.Split(style, ";") {
		kv := strings.SplitN(decl, ":", 2)
		if len(kv) == 2 && strings.TrimSpace(kv[0]) == prop {
			return strings.TrimSpace(kv[1])
		}
	}
	return ""
}

// isLightFill zwraca true, gdy wypełnienie jest jasne (rgb > ~200).
func isLightFill(style string) bool {
	idx := strings.Index(style, "fill:")
	if idx < 0 {
		return true
	}
	rest := style[idx+5:]
	end := strings.IndexAny(rest, ";}")
	if end >= 0 {
		rest = rest[:end]
	}
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "rgb(") {
		n := parseNumbers(rest)
		if len(n) >= 3 {
			return (n[0]+n[1]+n[2])/3 > 128
		}
	}
	if strings.HasPrefix(rest, "#") {
		hex := strings.TrimPrefix(rest, "#")
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		if len(hex) >= 6 {
			v, err := strconv.ParseUint(hex[:6], 16, 32)
			if err == nil {
				r := float64((v >> 16) & 0xff)
				g := float64((v >> 8) & 0xff)
				b := float64(v & 0xff)
				return (r+g+b)/3 > 128
			}
		}
	}
	switch strings.ToLower(rest) {
	case "black":
		return false
	case "white":
		return true
	}
	return true
}

// --- rasteryzacja i sztuka ---

type edge struct{ x1, y1, x2, y2 float64 }

func edgesOf(rings [][]point) []edge {
	var out []edge
	for _, ring := range rings {
		for i := 0; i < len(ring); i++ {
			a := ring[i]
			b := ring[(i+1)%len(ring)]
			out = append(out, edge{a.x, a.y, b.x, b.y})
		}
	}
	return out
}

// scanRow zwraca posortowane współrzędne przecięć poziomu y z krawędziami.
func scanRow(edges []edge, y float64, xs []float64) []float64 {
	xs = xs[:0]
	for _, e := range edges {
		if (e.y1 <= y && e.y2 > y) || (e.y2 <= y && e.y1 > y) {
			t := (y - e.y1) / (e.y2 - e.y1)
			xs = append(xs, e.x1+t*(e.x2-e.x1))
		}
	}
	sort.Float64s(xs)
	return xs
}

const (
	quadW = 8  // subpikseli siatki na kwadrant w poziomie
	quadH = 16 // subpikseli siatki na kwadrant w pionie
)

// drawText rasterzuje elementy <text> na siatkę ink (napis = tusz, jak białe kształty).
func drawText(ink []bool, gridW, gridH int, texts []textItem, ft *opentype.Font, s, offX, offY float64) {
	if ft == nil || len(texts) == 0 {
		return
	}
	faces := map[float64]font.Face{}
	faceFor := func(px float64) font.Face {
		if f, ok := faces[px]; ok {
			return f
		}
		f, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			return nil
		}
		faces[px] = f
		return f
	}
	for _, ti := range texts {
		px := ti.size * s
		if px < 2 {
			continue
		}
		face := faceFor(px)
		if face == nil {
			continue
		}
		// org to linia bazowa w jednostkach SVG -> subpiksele siatki.
		dot := fixed.Point26_6{
			X: fixed.Int26_6(int64(math.Round(ti.org.x*s+offX)) << 6),
			Y: fixed.Int26_6(int64(math.Round(ti.org.y*s+offY)) << 6),
		}
		for _, r := range ti.str {
			dr, mask, maskp, adv, ok := face.Glyph(dot, r)
			dot.X += adv
			if !ok || mask == nil {
				continue
			}
			// dr to prostokąt docelowy w subpikselach siatki;
			// maskp to punkt maski wyrównany z dr.Min.
			mb := mask.Bounds()
			for my := mb.Min.Y; my < mb.Max.Y; my++ {
				gy := dr.Min.Y + (my - mb.Min.Y) - maskp.Y
				if gy < 0 || gy >= gridH {
					continue
				}
				for mx := mb.Min.X; mx < mb.Max.X; mx++ {
					gx := dr.Min.X + (mx - mb.Min.X) - maskp.X
					if gx < 0 || gx >= gridW {
						continue
					}
					if a := maskAt(mask, mx, my); a > 100 {
						ink[gy*gridW+gx] = true
					}
				}
			}
		}
	}
}

// maskAt zwraca wartość alpha maski w punkcie (x,y) w jej współrzędnych obrazu.
func maskAt(m image.Image, x, y int) uint8 {
	_, _, _, a := m.At(x, y).RGBA()
	return uint8(a >> 8)
}

// renderArt renderuje kształty na siatkę i zwraca linie sztuki znakowej.
func renderArt(shapes []shape, texts []textItem, ft *opentype.Font, vbW, vbH float64, cols int) []string {
	rows := int(math.Round(float64(cols) * vbH * quadW / (vbW * quadH)))
	gridW := cols * 2 * quadW
	gridH := rows * 2 * quadH

	s := math.Min(float64(gridW)/vbW, float64(gridH)/vbH)
	offX := (float64(gridW) - vbW*s) / 2
	offY := (float64(gridH) - vbH*s) / 2

	var whiteE, blackE []edge
	for _, sh := range shapes {
		e := edgesOf(sh.rings)
		if sh.white {
			whiteE = append(whiteE, e...)
		} else {
			blackE = append(blackE, e...)
		}
	}

	ink := make([]bool, gridW*gridH)
	var xsW, xsB []float64
	for gy := 0; gy < gridH; gy++ {
		y := (float64(gy) + 0.5 - offY) / s
		xsW = scanRow(whiteE, y, xsW)
		xsB = scanRow(blackE, y, xsB)
		row := ink[gy*gridW : (gy+1)*gridW]
		fill := func(xs []float64, set func(int, bool)) {
			for i := 0; i+1 < len(xs); i += 2 {
				px0 := int(math.Floor(xs[i]*s + offX - 0.5))
				px1 := int(math.Ceil(xs[i+1]*s + offX - 0.5))
				if px0 < 0 {
					px0 = 0
				}
				if px1 > gridW {
					px1 = gridW
				}
				for px := px0; px < px1; px++ {
					set(px, true)
				}
			}
		}
		fill(xsW, func(px int, v bool) { row[px] = v })
		fill(xsB, func(px int, v bool) { row[px] = !v })
	}

	drawText(ink, gridW, gridH, texts, ft, s, offX, offY)

	// indeks = tl*8 + tr*4 + bl*2 + br
	quadChar := [16]rune{
		' ', '▗', '▖', '▄', // ---, br, bl, bl+br
		'▝', '▐', '▞', '▟', // tr, tr+br, tr+bl, tr+bl+br
		'▘', '▚', '▌', '▙', // tl, tl+br, tl+bl, tl+bl+br
		'▀', '▜', '▛', '█', // tl+tr, tl+tr+br, tl+tr+bl, all
	}

	cellW := 2 * quadW
	cellH := 2 * quadH
	lines := make([]string, 0, rows)
	for cy := 0; cy < rows; cy++ {
		var sb strings.Builder
		for cx := 0; cx < cols; cx++ {
			bits := 0
			// tl=8, tr=4, bl=2, br=1
			quads := [4]struct{ qx, qy, bit int }{
				{0, 0, 8}, {1, 0, 4}, {0, 1, 2}, {1, 1, 1},
			}
			for _, q := range quads {
				x0 := cx*cellW + q.qx*quadW
				y0 := cy*cellH + q.qy*quadH
				cnt := 0
				for gy := y0; gy < y0+quadH; gy++ {
					base := gy * gridW
					for gx := x0; gx < x0+quadW; gx++ {
						if ink[base+gx] {
							cnt++
						}
					}
				}
				if cnt*2 >= quadW*quadH {
					bits |= q.bit
				}
			}
			sb.WriteRune(quadChar[bits])
		}
		lines = append(lines, strings.TrimRight(sb.String(), " "))
	}
	return lines
}

// --- generowanie pliku .go ---

const logoGoTemplate = `// Code generated by cmd/logo-gen z assets/cli-logo.svg. NIE EDYTUJ —
// po zmianie assets/cli-logo.svg uruchom: go run ./cmd/logo-gen -in assets/cli-logo.svg -dark-ink -style braille -cols 42
package logo

import (
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const art = %s

const reset = "\x1b[0m"

const (
	iconDarkBG      = "\x1b[38;2;103;232;249m"
	iconLightBG     = "\x1b[38;2;14;116;144m"
	highlightDarkBG = "\x1b[38;2;251;191;36m"
	highlightLightBG = "\x1b[38;2;194;65;12m"
	wordDarkBG      = "\x1b[38;2;248;250;252m"
	wordLightBG     = "\x1b[38;2;15;23;42m"
	tagDarkBG       = "\x1b[38;2;148;163;184m"
	tagLightBG      = "\x1b[38;2;71;85;105m"
)

// Light zwraca logo w jasnym wariancie (białe wypełnienie rgb(255,255,255))
// z kolorami ANSI — do terminali o ciemnym tle.
func Light() string {
	return "\x1b[38;2;255;255;255m" + art + reset
}

// Dark zwraca logo w ciemnym wariancie (wypełnienie rgb(0,0,0))
// z kolorami ANSI — do terminali o jasnym tle.
func Dark() string {
	return "\x1b[38;2;0;0;0m" + art + reset
}

// Plain zwraca samą sztukę znakową bez kodów ANSI.
func Plain() string {
	return art
}

func wordmarkLines() []string {
	return []string{"CRONAZ"}
}

func animationFrameCount() int {
	return strings.Count(art, "\n") + 1
}

func drawingArt(frame int) []string {
	lines := strings.Split(art, "\n")
	if frame < 0 {
		return lines
	}
	for row := frame + 1; row < len(lines); row++ {
		lines[row] = strings.Repeat(" ", len([]rune(lines[row])))
	}
	return lines
}

func colorizeIconLine(line string, frame int, lightBackground bool) string {
	baseColor, highlightColor := iconDarkBG, highlightDarkBG
	if lightBackground {
		baseColor, highlightColor = iconLightBG, highlightLightBG
	}
	var b strings.Builder
	b.WriteString(baseColor)
	activeColor := baseColor
	width := len([]rune(line))
	highlightAt := 0
	if frame >= 0 && animationFrameCount() > 1 {
		highlightAt = frame * (width - 1) / (animationFrameCount() - 1)
	}
	for x, char := range []rune(line) {
		color := baseColor
		if frame >= 0 && x >= highlightAt-1 && x <= highlightAt+1 {
			color = highlightColor
		}
		if color != activeColor {
			b.WriteString(color)
			activeColor = color
		}
		b.WriteRune(char)
	}
	b.WriteString(reset)
	return b.String()
}

func renderBanner(w io.Writer, frame int, withColor, lightBackground bool) {
	lines := drawingArt(frame)
	wordmark := wordmarkLines()
	wordStart := (len(lines) - len(wordmark)) / 2
	wordEnd := wordStart + len(wordmark)
	tagline := map[int]string{
		wordStart - 2:             "✦  WINDOWS TOOLCHAIN",
		wordEnd + 1:               "BUILD  ·  PACKAGE  ·  SHIP",
		wordEnd + 3:               "GO  +  NSIS  +  WEBVIEW2",
	}
	for row, line := range lines {
		text, isWordmark := "", false
		if row >= wordStart && row < wordEnd {
			text, isWordmark = wordmark[row-wordStart], true
		} else {
			text = tagline[row]
		}
		if withColor {
			io.WriteString(w, colorizeIconLine(line, frame, lightBackground))
		} else {
			io.WriteString(w, line)
		}
		if text != "" {
			io.WriteString(w, "   ")
			if withColor {
				if isWordmark {
					color := wordDarkBG
					if lightBackground {
						color = wordLightBG
					}
					io.WriteString(w, color)
					io.WriteString(w, "\x1b[1m")
				} else {
					color := tagDarkBG
					if lightBackground {
						color = tagLightBG
					}
					io.WriteString(w, color)
				}
			}
			io.WriteString(w, text)
		}
		if withColor {
			io.WriteString(w, reset)
		}
		io.WriteString(w, "\n")
	}
}

var vtOnce sync.Once
var vtEnabled bool

// enableVT włącza przetwarzanie ANSI w konsoli Windows (gdy potrzeba).
func enableVT() bool {
	vtOnce.Do(func() {
		if os.Getenv("TERM") == "dumb" {
			return
		}
		vtEnabled = enableVirtualTerminal() == nil
	})
	return vtEnabled
}

// Print animuje emblem w terminalu interaktywnym, a w pozostałych przypadkach
// wypisuje statyczny banner. NO_COLOR wyłącza kolory, a TERM=dumb animację.
func Print(w io.Writer) {
	ansiEnabled := os.Getenv("TERM") != "dumb" && enableVT()
	withColor := os.Getenv("NO_COLOR") == "" && ansiEnabled
	lightBackground := colorfgbBg() == "7" || colorfgbBg() == "15"
	animated := ansiEnabled && isTerminalOutput(w)
	frames := 1
	if animated {
		frames = animationFrameCount()
	}
	for frame := 0; frame < frames; frame++ {
		if frame > 0 {
			io.WriteString(w, "\x1b["+strconv.Itoa(strings.Count(art, "\n")+1)+"A")
		}
		renderFrame := -1
		if animated {
			renderFrame = frame
		}
		renderBanner(w, renderFrame, withColor, lightBackground)
		if frame+1 < frames {
			time.Sleep(45 * time.Millisecond)
		}
	}
}

// colorfgbBg zwraca pole tła z COLORFGBG (format fg;bg), np. "0;7".
func colorfgbBg() string {
	v := os.Getenv("COLORFGBG")
	if i := strings.LastIndexByte(v, ';'); i >= 0 {
		return v[i+1:]
	}
	return ""
}
`

func renderGoFile(artLines []string) string {
	art := strings.Join(artLines, "\n")
	lit := strconv.Quote(art)
	return fmt.Sprintf(logoGoTemplate, lit)
}

// renderBrailleArt renderuje kształty na siatkę i zwraca linie z znakami
// Braille'a (2x4 punkty na komórkę). Daje dwa razy więcej pionowych
// podpikseli niż bloki kwadrantowe przy tej samej szerokości w znakach.
func renderBrailleArt(shapes []shape, texts []textItem, ft *opentype.Font, vbW, vbH float64, cols int) []string {
	rows := int(math.Round(float64(cols) * vbH / (2 * vbW)))
	if rows < 1 {
		rows = 1
	}
	dotW := cols * 2
	dotH := rows * 4
	sub := 8 // subpiksele na punkt Braille'a
	gridW := dotW * sub
	gridH := dotH * sub

	s := math.Min(float64(gridW)/vbW, float64(gridH)/vbH)
	offX := (float64(gridW) - vbW*s) / 2
	offY := (float64(gridH) - vbH*s) / 2

	var whiteE, blackE []edge
	for _, sh := range shapes {
		e := edgesOf(sh.rings)
		if sh.white {
			whiteE = append(whiteE, e...)
		} else {
			blackE = append(blackE, e...)
		}
	}
	ink := make([]bool, gridW*gridH)
	var xsW, xsB []float64
	for gy := 0; gy < gridH; gy++ {
		y := (float64(gy) + 0.5 - offY) / s
		xsW = scanRow(whiteE, y, xsW)
		xsB = scanRow(blackE, y, xsB)
		row := ink[gy*gridW : (gy+1)*gridW]
		fill := func(xs []float64, set func(int, bool)) {
			for i := 0; i+1 < len(xs); i += 2 {
				px0 := int(math.Floor(xs[i]*s + offX - 0.5))
				px1 := int(math.Ceil(xs[i+1]*s + offX - 0.5))
				if px0 < 0 {
					px0 = 0
				}
				if px1 > gridW {
					px1 = gridW
				}
				for px := px0; px < px1; px++ {
					set(px, true)
				}
			}
		}
		fill(xsW, func(px int, v bool) { row[px] = v })
		fill(xsB, func(px int, v bool) { row[px] = !v })
	}

	drawText(ink, gridW, gridH, texts, ft, s, offX, offY)

	// mapowanie bitów Braille'a: kolumna 0/1, wiersz 0..3
	bits := [2][4]int{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
	lines := make([]string, 0, rows)
	for ry := 0; ry < rows; ry++ {
		var sb strings.Builder
		for cx := 0; cx < cols; cx++ {
			v := 0
			for dx := 0; dx < 2; dx++ {
				for dy := 0; dy < 4; dy++ {
					x0 := (cx*2 + dx) * sub
					y0 := (ry*4 + dy) * sub
					cnt := 0
					for gy := y0; gy < y0+sub; gy++ {
						base := gy * gridW
						for gx := x0; gx < x0+sub; gx++ {
							if ink[base+gx] {
								cnt++
							}
						}
					}
					if cnt*2 >= sub*sub {
						v |= bits[dx][dy]
					}
				}
			}
			sb.WriteRune(rune(0x2800 + v))
		}
		lines = append(lines, strings.TrimRight(sb.String(), "\u2800"))
	}
	return lines
}

func main() {
	in := flag.String("in", "assets/logo.svg", "wejściowy plik SVG")
	out := flag.String("out", "internal/logo/logo.go", "plik wyjściowy .go")
	cols := flag.Int("cols", 100, "szerokość logo w znakach terminala")
	style := flag.String("style", "quad", "styl znaków: quad (bloki kwadrantowe) lub braille")
	darkInk := flag.Bool("dark-ink", false, "traktuj ciemne kształty jak tusz (np. assets/cli-logo.svg)")
	preview := flag.Bool("preview", false, "wypisz podgląd sztuki (bez kolorów) na stdout")
	fontPath := flag.String("font", `C:\Windows\Fonts\segoeuib.ttf`, "plik TTF do renderowania elementów <text> (pusty = pomiń tekst)")
	flag.Parse()

	p, err := parseSVG(*in)
	if err != nil {
		fmt.Fprintf(os.Stderr, "logo-gen: %v\n", err)
		os.Exit(1)
	}

	if *darkInk {
		for i := range p.shapes {
			p.shapes[i].white = true
		}
	}

	var ft *opentype.Font
	if *fontPath != "" && len(p.texts) > 0 {
		if data, err := os.ReadFile(*fontPath); err == nil {
			if f, err := opentype.Parse(data); err == nil {
				ft = f
			} else {
				fmt.Fprintf(os.Stderr, "logo-gen: ostrzeżenie: nie udało się sparsować fontu %s: %v\n", *fontPath, err)
			}
		} else {
			fmt.Fprintf(os.Stderr, "logo-gen: ostrzeżenie: nie znaleziono fontu %s — tekst SVG zostanie pominięty\n", *fontPath)
		}
	}

	var lines []string
	switch *style {
	case "braille":
		lines = renderBrailleArt(p.shapes, p.texts, ft, p.vbW, p.vbH, *cols)
	default:
		lines = renderArt(p.shapes, p.texts, ft, p.vbW, p.vbH, *cols)
	}
	// przytnij puste wiersze na górze i dole
	trim := func(s string) string { return strings.TrimSpace(strings.Trim(s, "\u2800")) }
	for len(lines) > 0 && trim(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && trim(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	if *preview {
		fmt.Println(strings.Join(lines, "\n"))
		return
	}

	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "logo-gen: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, []byte(renderGoFile(lines)), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "logo-gen: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("logo-gen: zapisano %s (%d x %d znaków)\n", *out, *cols, len(lines))
}
