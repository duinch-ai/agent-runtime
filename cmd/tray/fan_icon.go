package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"time"
)

type statusFanSpec struct {
	ID      string
	Tooltip string
	PNG     []byte
}

// renderSingleAgentFanPNG draws a crisp 44x36 (@2x for 22x18pt) monochrome template fan gauge
// with a distinct mini agent emblem at the center so each agent is immediately recognizable.
func renderSingleAgentFanPNG(rt trayRuntime) []byte {
	var segs []float64
	for _, l := range rt.Limits {
		if len(segs) >= 2 {
			break
		}
		segs = append(segs, effectiveLimitPct(l))
	}
	if len(segs) == 0 {
		segs = append(segs, 0)
	}
	return renderFanCanvas(44, 36, segs, rt.ID)
}

// renderUsageFanPNG draws a crisp semi-circular fan gauge icon (44x44 @2x)
// for platforms without multi-item status bar support.
func renderUsageFanPNG(runtimes []trayRuntime) []byte {
	if len(runtimes) == 0 {
		return trayIcon
	}
	var segs []float64
	if len(runtimes) == 1 && len(runtimes[0].Limits) > 1 {
		for _, l := range runtimes[0].Limits {
			if len(segs) >= 4 {
				break
			}
			segs = append(segs, effectiveLimitPct(l))
		}
	} else {
		for _, rt := range runtimes {
			if len(segs) >= 4 {
				break
			}
			segs = append(segs, peakRuntimePct(rt))
		}
	}
	if len(segs) == 0 {
		segs = append(segs, 0)
	}
	return renderFanCanvas(44, 44, segs, "")
}

func renderFanCanvas(outW, outH int, segs []float64, agentID string) []byte {
	const ssScale = 4
	ssW, ssH := outW*ssScale, outH*ssScale
	img := image.NewNRGBA(image.Rect(0, 0, ssW, ssH))

	// Upper semicircular gauge arc
	cx, cy := float64(ssW)/2.0, float64(ssH)*0.80
	minDim := math.Min(float64(ssW), float64(ssH))
	rOuter := minDim * 0.64
	rInner := minDim * 0.44
	gapDeg := 12.0
	if len(segs) == 1 {
		gapDeg = 0
	}
	totalSpan := 180.0 - gapDeg*float64(len(segs)-1)
	segSpan := totalSpan / float64(len(segs))

	// macOS template image: black with layered alpha (system tints automatically for Light/Dark bar)
	trackCol := color.RGBA{R: 0, G: 0, B: 0, A: 72}
	activeCol := color.RGBA{R: 0, G: 0, B: 0, A: 255}

	for i, pct := range segs {
		aStart := 180.0 + float64(i)*(segSpan+gapDeg)
		aEnd := aStart + segSpan
		drawAnnularArc(img, cx, cy, rInner, rOuter, aStart, aEnd, trackCol)
		if pct > 0 {
			// Bottom-up fill: left wing fills 180->top; right wing fills 360->top symmetrically.
			if len(segs) == 2 && i == 1 {
				fillStart := aEnd - segSpan*(pct/100.0)
				drawAnnularArc(img, cx, cy, rInner, rOuter, fillStart, aEnd, activeCol)
			} else {
				fillEnd := aStart + segSpan*(pct/100.0)
				drawAnnularArc(img, cx, cy, rInner, rOuter, aStart, fillEnd, activeCol)
			}
		}
	}

	// Distinct mini agent emblem centered under the fan arc
	emblemCY := cy - minDim*0.09
	emblemR := minDim * 0.24
	drawAgentEmblem(img, strings.ToLower(strings.TrimSpace(agentID)), cx, emblemCY, emblemR, activeCol)

	out := downsampleNx(img, outW, outH, ssScale)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return trayIcon
	}
	return buf.Bytes()
}

func drawAgentEmblem(img *image.NRGBA, agentID string, cx, cy, r float64, col color.RGBA) {
	stroke := math.Max(4.0, r*0.38)
	switch agentID {
	case "antigravity":
		// Sharp chevron/A-peak matching Antigravity logo
		topX, topY := cx, cy-r*0.95
		leftX, leftY := cx-r*0.85, cy+r*0.75
		rightX, rightY := cx+r*0.85, cy+r*0.75
		drawThickLine(img, leftX, leftY, topX, topY, stroke, col)
		drawThickLine(img, topX, topY, rightX, rightY, stroke, col)
	case "claude":
		// 6-ray starburst matching Claude logo
		for i := 0; i < 3; i++ {
			ang := float64(i) * math.Pi / 3.0
			dx := math.Cos(ang) * r * 0.95
			dy := math.Sin(ang) * r * 0.95
			drawThickLine(img, cx-dx, cy-dy, cx+dx, cy+dy, stroke*0.85, col)
		}
	case "codex":
		// Terminal prompt ">_" matching Codex CLI
		lx := cx - r*0.85
		mx := cx - r*0.15
		drawThickLine(img, lx, cy-r*0.65, mx, cy, stroke*0.9, col)
		drawThickLine(img, mx, cy, lx, cy+r*0.65, stroke*0.9, col)
		drawThickLine(img, cx+r*0.1, cy+r*0.65, cx+r*0.95, cy+r*0.65, stroke*0.9, col)
	case "opencode":
		// Rounded square ring
		drawAnnularArc(img, cx, cy, r*0.45, r*0.85, 0, 360, col)
	default:
		fillCircle(img, cx, cy, r*0.42, col)
	}
}

func drawThickLine(img *image.NRGBA, x1, y1, x2, y2, thickness float64, col color.RGBA) {
	radius := thickness / 2.0
	minX := int(math.Floor(math.Min(x1, x2) - radius - 1))
	maxX := int(math.Ceil(math.Max(x1, x2) + radius + 1))
	minY := int(math.Floor(math.Min(y1, y2) - radius - 1))
	maxY := int(math.Ceil(math.Max(y1, y2) + radius + 1))

	vx, vy := x2-x1, y2-y1
	segLenSq := vx*vx + vy*vy

	for y := minY; y <= maxY; y++ {
		if y < 0 || y >= img.Bounds().Dy() {
			continue
		}
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			if x < 0 || x >= img.Bounds().Dx() {
				continue
			}
			px := float64(x) + 0.5
			t := 0.0
			if segLenSq > 0 {
				t = ((px-x1)*vx + (py-y1)*vy) / segLenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			projX := x1 + t*vx
			projY := y1 + t*vy
			if math.Hypot(px-projX, py-projY) <= radius {
				blendPixel(img, x, y, col)
			}
		}
	}
}

func effectiveLimitPct(l trayLimit) float64 {
	if l.ResetsAt > 0 && l.ResetsAt <= time.Now().Unix() {
		return 0
	}
	if l.UsedPercent < 0 {
		return 0
	}
	if l.UsedPercent > 100 {
		return 100
	}
	return l.UsedPercent
}

func peakRuntimePct(rt trayRuntime) float64 {
	peak := 0.0
	for _, l := range rt.Limits {
		if p := effectiveLimitPct(l); p > peak {
			peak = p
		}
	}
	return peak
}

func drawAnnularArc(img *image.NRGBA, cx, cy, rIn, rOut, degStart, degEnd float64, col color.RGBA) {
	if degEnd <= degStart {
		return
	}
	minX := int(math.Floor(cx - rOut - 1))
	maxX := int(math.Ceil(cx + rOut + 1))
	minY := int(math.Floor(cy - rOut - 1))
	maxY := int(math.Ceil(cy + rOut + 1))

	for y := minY; y <= maxY; y++ {
		if y < 0 || y >= img.Bounds().Dy() {
			continue
		}
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			if x < 0 || x >= img.Bounds().Dx() {
				continue
			}
			dx := float64(x) + 0.5 - cx
			r := math.Hypot(dx, dy)
			if r < rIn || r > rOut {
				continue
			}
			ang := math.Atan2(dy, dx) * 180.0 / math.Pi
			if ang < 0 {
				ang += 360.0
			}
			if ang >= degStart && ang <= degEnd {
				blendPixel(img, x, y, col)
			}
		}
	}
}

func fillCircle(img *image.NRGBA, cx, cy, radius float64, col color.RGBA) {
	minX := int(math.Floor(cx - radius - 1))
	maxX := int(math.Ceil(cx + radius + 1))
	minY := int(math.Floor(cy - radius - 1))
	maxY := int(math.Ceil(cy + radius + 1))
	for y := minY; y <= maxY; y++ {
		if y < 0 || y >= img.Bounds().Dy() {
			continue
		}
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			if x < 0 || x >= img.Bounds().Dx() {
				continue
			}
			dx := float64(x) + 0.5 - cx
			if math.Hypot(dx, dy) <= radius {
				blendPixel(img, x, y, col)
			}
		}
	}
}

func blendPixel(img *image.NRGBA, x, y int, src color.RGBA) {
	if src.A == 0 {
		return
	}
	dst := img.NRGBAAt(x, y)
	sa := float64(src.A) / 255.0
	da := float64(dst.A) / 255.0
	outA := sa + da*(1-sa)
	if outA == 0 {
		return
	}
	r := (float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / outA
	g := (float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / outA
	b := (float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / outA
	img.SetNRGBA(x, y, color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(b)),
		A: uint8(math.Round(outA * 255)),
	})
}

func downsampleNx(src *image.NRGBA, outW, outH, scale int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	samples := scale * scale
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			var r, g, b, a int
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					c := src.NRGBAAt(x*scale+dx, y*scale+dy)
					r += int(c.R)
					g += int(c.G)
					b += int(c.B)
					a += int(c.A)
				}
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r / samples),
				G: uint8(g / samples),
				B: uint8(b / samples),
				A: uint8(a / samples),
			})
		}
	}
	return dst
}
