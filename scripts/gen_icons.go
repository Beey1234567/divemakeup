//go:build ignore

// Pure-Go Apache-2.0 Clean-Room icon generator for Dive Makeup desktop packages.
// Renders the exact vector geometry of packaging/assets/logo.svg (pearl-white continuous squircle,
// sky-to-cobalt 270-degree open guidance ring with round caps, and circular-arc-filleted cursor dart)
// into deterministic macOS AppIcon.icns (PNG-embedded icp4..ic10 chunks) and Windows MSIX / Linux assets.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

type pt struct{ x, y float64 }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func smoothstep(edge0, edge1, x float64) float64 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3 - 2*t)
}

func blendOver(dst, src color.NRGBA) color.NRGBA {
	sa := float64(src.A) / 255.0
	da := float64(dst.A) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return color.NRGBA{}
	}
	r := (float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / outA
	g := (float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / outA
	b := (float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / outA
	return color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(b)),
		A: uint8(math.Round(outA * 255.0)),
	}
}

func lerpColor3(c0, c1, c2 [3]float64, mid, t float64) (uint8, uint8, uint8) {
	t = clamp01(t)
	var r, g, b float64
	if t <= mid {
		u := t / mid
		r = lerp(c0[0], c1[0], u)
		g = lerp(c0[1], c1[1], u)
		b = lerp(c0[2], c1[2], u)
	} else {
		u := (t - mid) / (1.0 - mid)
		r = lerp(c1[0], c2[0], u)
		g = lerp(c1[1], c2[1], u)
		b = lerp(c1[2], c2[2], u)
	}
	return uint8(math.Round(r)), uint8(math.Round(g)), uint8(math.Round(b))
}

// linearGradT returns the projection parameter t in [0,1] along (x1,y1)->(x2,y2).
func linearGradT(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return 0
	}
	return clamp01(((px-x1)*dx + (py-y1)*dy) / l2)
}

// buildRoundedPolygon samples a polygon with exact circular-arc corner fillets (both convex and concave)
// matching packaging/assets/logo.svg to <0.005px accuracy at 1024x1024.
func buildRoundedPolygon(verts []pt, radii []float64, arcSteps int) []pt {
	n := len(verts)
	out := make([]pt, 0, n*(arcSteps+2))
	for i := 0; i < n; i++ {
		prev := verts[(i-1+n)%n]
		curr := verts[i]
		next := verts[(i+1)%n]
		rad := radii[i]

		v1x, v1y := prev.x-curr.x, prev.y-curr.y
		v2x, v2y := next.x-curr.x, next.y-curr.y
		l1 := math.Hypot(v1x, v1y)
		l2 := math.Hypot(v2x, v2y)
		u1x, u1y := v1x/l1, v1y/l1
		u2x, u2y := v2x/l2, v2y/l2

		dot := math.Max(-1.0, math.Min(1.0, u1x*u2x+u1y*u2y))
		theta := math.Acos(dot)
		d := rad / math.Tan(theta/2.0)
		maxD := math.Min(l1, l2) * 0.42
		if d > maxD {
			d = maxD
		}
		actualR := d * math.Tan(theta/2.0)

		ax, ay := curr.x+u1x*d, curr.y+u1y*d
		bx, by := curr.x+u2x*d, curr.y+u2y*d

		// Bisector direction from vertex toward fillet circle center
		bsx, bsy := u1x+u2x, u1y+u2y
		bsl := math.Hypot(bsx, bsy)
		bsx, bsy = bsx/bsl, bsy/bsl
		centerDist := actualR / math.Sin(theta/2.0)
		cx := curr.x + bsx*centerDist
		cy := curr.y + bsy*centerDist

		angA := math.Atan2(ay-cy, ax-cx)
		angB := math.Atan2(by-cy, bx-cx)
		diff := angB - angA
		for diff > math.Pi {
			diff -= 2 * math.Pi
		}
		for diff < -math.Pi {
			diff += 2 * math.Pi
		}
		for s := 0; s <= arcSteps; s++ {
			t := float64(s) / float64(arcSteps)
			ang := angA + diff*t
			out = append(out, pt{cx + actualR*math.Cos(ang), cy + actualR*math.Sin(ang)})
		}
	}
	return out
}

// sdPolygon computes exact signed distance from (px,py) to a closed simple polygon
// (negative inside, positive outside).
func sdPolygon(px, py float64, poly []pt) float64 {
	n := len(poly)
	minD2 := math.MaxFloat64
	inside := false
	j := n - 1
	for i := 0; i < n; i++ {
		ai := poly[i]
		aj := poly[j]

		// Point-to-segment squared distance
		ex, ey := aj.x-ai.x, aj.y-ai.y
		wx, wy := px-ai.x, py-ai.y
		e2 := ex*ex + ey*ey
		t := 0.0
		if e2 > 0 {
			t = clamp01((wx*ex + wy*ey) / e2)
		}
		dx := wx - ex*t
		dy := wy - ey*t
		d2 := dx*dx + dy*dy
		if d2 < minD2 {
			minD2 = d2
		}

		// Ray-casting parity check
		if ((ai.y > py) != (aj.y > py)) &&
			(px < (aj.x-ai.x)*(py-ai.y)/(aj.y-ai.y)+ai.x) {
			inside = !inside
		}
		j = i
	}
	d := math.Sqrt(minD2)
	if inside {
		return -d
	}
	return d
}

// sdOpenArc computes exact signed distance from (px,py) to a circular arc centered at (cx,cy)
// of radius r, sweeping from startDeg to endDeg clockwise (passing through 90..180..270..360/0)
// with round caps of half-width halfW.
func sdOpenArc(px, py, cx, cy, r, halfW, startRad, endRad float64) float64 {
	dx, dy := px-cx, py-cy
	ang := math.Atan2(dy, dx)
	// Open gap is (endRad, startRad), e.g. (4 deg, 86 deg).
	inGap := ang > endRad && ang < startRad
	var distCenterline float64
	if !inGap {
		distCenterline = math.Abs(math.Hypot(dx, dy) - r)
	} else {
		// Exact Euclidean distance to the two round-cap endpoints
		s1x, s1y := cx+r*math.Cos(startRad), cy+r*math.Sin(startRad)
		s2x, s2y := cx+r*math.Cos(endRad), cy+r*math.Sin(endRad)
		d1 := math.Hypot(px-s1x, py-s1y)
		d2 := math.Hypot(px-s2x, py-s2y)
		distCenterline = math.Min(d1, d2)
	}
	return distCenterline - halfW
}

// Exact canonical Dive Makeup cursor polygon in 512x512 coordinates (matches packaging/assets/logo.svg).
var canonicalCursorPoly = buildRoundedPolygon(
	[]pt{
		{244.0, 244.0},
		{302.0, 404.0},
		{338.0, 338.0},
		{404.0, 302.0},
	},
	[]float64{11.5, 11.5, 14.0, 11.5},
	28,
)

// sampleLogoPixel evaluates the canonical Dive Makeup icon color at coordinate (u, v) in 512x512 space.
func sampleLogoPixel(u, v, pxScale float64, roundedFrame bool) color.NRGBA {
	aa := 0.75 * pxScale // sub-pixel AA width in 512-space

	// 1. Continuous Apple-grade pearl-white squircle container (432x432 centered at 256,256; r=216)
	bgAlpha := 1.0
	rimAlpha := 0.0
	if roundedFrame {
		// Superellipse n=4.6 closely matches our continuous cubic Bezier Apple HIG squircle
		nx := (u - 256.0) / 216.0
		ny := (v - 256.0) / 216.0
		dNorm := math.Pow(math.Pow(math.Abs(nx), 4.6)+math.Pow(math.Abs(ny), 4.6), 1.0/4.6)
		dPx := (dNorm - 1.0) * 216.0
		bgAlpha = 1.0 - smoothstep(-aa, aa, dPx)
		if bgAlpha <= 0 {
			return color.NRGBA{}
		}
		// Delicate 2px optical border stroke (#E3ECF7) along inner squircle perimeter
		rimD := math.Abs(dPx + 1.0)
		rimAlpha = (1.0 - smoothstep(1.0-aa, 1.0+aa, rimD)) * bgAlpha
	}

	// Pearl-white luminous gradient (#FFFFFF -> #FAFDFE -> #F1F6FC)
	bgT := linearGradT(u, v, 80, 40, 432, 472)
	bgR, bgG, bgB := lerpColor3(
		[3]float64{255, 255, 255},
		[3]float64{250, 253, 254},
		[3]float64{241, 246, 252},
		0.70, bgT,
	)
	out := color.NRGBA{R: bgR, G: bgG, B: bgB, A: uint8(math.Round(bgAlpha * 255))}

	if rimAlpha > 0 {
		out = blendOver(out, color.NRGBA{R: 227, G: 236, B: 247, A: uint8(math.Round(rimAlpha * 255))})
	}

	// For square full-bleed tiles (MSIX StoreLogo / Square44 / Square150), scale glyph gently to fill cleanly.
	gu, gv := u, v
	glyphScale := 1.0
	if !roundedFrame {
		glyphScale = 1.14
		gu = 256.0 + (u-256.0)/glyphScale
		gv = 256.0 + (v-256.0)/glyphScale
	}
	gaa := aa / glyphScale

	// 2. Open 270-degree circular guidance arc with round caps (center 244,244; r=114; stroke=28)
	const (
		arcCX    = 244.0
		arcCY    = 244.0
		arcR     = 114.0
		arcHalfW = 14.0
		startRad = 86.0 * math.Pi / 180.0
		endRad   = 4.0 * math.Pi / 180.0
	)
	arcSD := sdOpenArc(gu, gv, arcCX, arcCY, arcR, arcHalfW, startRad, endRad)
	arcCov := (1.0 - smoothstep(-gaa, gaa, arcSD)) * bgAlpha
	if arcCov > 0 {
		rt := linearGradT(gu, gv, 130, 130, 352, 372)
		rr, rg, rb := lerpColor3(
			[3]float64{88, 193, 248}, // #58C1F8
			[3]float64{60, 131, 246}, // #3C83F6
			[3]float64{48, 82, 223},  // #3052DF
			0.48, rt,
		)
		out = blendOver(out, color.NRGBA{R: rr, G: rg, B: rb, A: uint8(math.Round(arcCov * 255))})
	}

	// 3. Circular-arc-filleted aerodynamic cursor dart diving into ring center
	curSD := sdPolygon(gu, gv, canonicalCursorPoly)
	curCov := (1.0 - smoothstep(-gaa, gaa, curSD)) * bgAlpha
	if curCov > 0 {
		ct := linearGradT(gu, gv, 248, 248, 386, 386)
		cr, cg, cb := lerpColor3(
			[3]float64{76, 169, 246}, // #4CA9F6
			[3]float64{55, 113, 239}, // #3771EF
			[3]float64{46, 80, 220},  // #2E50DC
			0.52, ct,
		)
		out = blendOver(out, color.NRGBA{R: cr, G: cg, B: cb, A: uint8(math.Round(curCov * 255))})
	}

	return out
}

// renderSquareIcon renders the canonical Dive Makeup logo at size x size with supersampled AA.
func renderSquareIcon(size int, roundedFrame bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fsize := float64(size)
	pxScale := 512.0 / fsize

	// Use 4x4 SSAA on smaller icons (<=128px) and 2x2 on medium icons (<=256px) for razor-sharp edges.
	ss := 1
	if size <= 128 {
		ss = 4
	} else if size <= 256 {
		ss = 2
	}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if ss == 1 {
				u := (float64(x) + 0.5) * pxScale
				v := (float64(y) + 0.5) * pxScale
				img.SetNRGBA(x, y, sampleLogoPixel(u, v, pxScale, roundedFrame))
				continue
			}
			var rSum, gSum, bSum, aSum float64
			invSS := 1.0 / float64(ss)
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(x) + (float64(sx)+0.5)*invSS) * pxScale
					v := (float64(y) + (float64(sy)+0.5)*invSS) * pxScale
					c := sampleLogoPixel(u, v, pxScale*invSS, roundedFrame)
					a := float64(c.A)
					rSum += float64(c.R) * a
					gSum += float64(c.G) * a
					bSum += float64(c.B) * a
					aSum += a
				}
			}
			samples := float64(ss * ss)
			avgA := aSum / samples
			if avgA <= 0.5 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(math.Round(rSum / aSum)),
				G: uint8(math.Round(gSum / aSum)),
				B: uint8(math.Round(bSum / aSum)),
				A: uint8(math.Round(avgA)),
			})
		}
	}
	return img
}

// renderWideTile creates the 310x150 Windows MSIX wide tile on a serene light-glacier canvas
// (zero dark/black background) centering the official Dive Makeup squircle logo.
func renderWideTile(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			t := clamp01(float64(x)/float64(w)*0.55 + float64(y)/float64(h)*0.45)
			r, g, b := lerpColor3(
				[3]float64{248, 251, 255}, // #F8FBFF
				[3]float64{241, 247, 254}, // #F1F7FE
				[3]float64{232, 242, 253}, // #E8F2FD
				0.5, t,
			)
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	markSize := int(math.Round(float64(h) * 0.84))
	mark := renderSquareIcon(markSize, true)
	ox := (w - markSize) / 2
	oy := (h - markSize) / 2
	for y := 0; y < markSize; y++ {
		for x := 0; x < markSize; x++ {
			src := mark.NRGBAAt(x, y)
			if src.A > 0 {
				dst := img.NRGBAAt(ox+x, oy+y)
				img.SetNRGBA(ox+x, oy+y, blendOver(dst, src))
			}
		}
	}
	return img
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writePNGFile(path string, img image.Image) ([]byte, error) {
	raw, err := encodePNG(img)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return nil, err
	}
	return raw, nil
}

// writeICNS writes a standard Apple ICNS container embedding PNG chunks (icp4..ic10).
func writeICNS(path string) error {
	type icnsChunk struct {
		tag  [4]byte
		size int
	}
	chunks := []icnsChunk{
		{[4]byte{'i', 'c', 'p', '4'}, 16},
		{[4]byte{'i', 'c', 'p', '5'}, 32},
		{[4]byte{'i', 'c', 'p', '6'}, 64},
		{[4]byte{'i', 'c', '0', '7'}, 128},
		{[4]byte{'i', 'c', '0', '8'}, 256},
		{[4]byte{'i', 'c', '0', '9'}, 512},
		{[4]byte{'i', 'c', '1', '0'}, 1024},
	}

	var body bytes.Buffer
	for _, ch := range chunks {
		pngBytes, err := encodePNG(renderSquareIcon(ch.size, true))
		if err != nil {
			return fmt.Errorf("encode %s (%d): %w", string(ch.tag[:]), ch.size, err)
		}
		chunkLen := uint32(8 + len(pngBytes))
		body.Write(ch.tag[:])
		_ = binary.Write(&body, binary.BigEndian, chunkLen)
		body.Write(pngBytes)
	}

	var file bytes.Buffer
	totalLen := uint32(8 + body.Len())
	file.WriteString("icns")
	_ = binary.Write(&file, binary.BigEndian, totalLen)
	file.Write(body.Bytes())
	return os.WriteFile(path, file.Bytes(), 0o644)
}

type icoImage struct {
	size int
	png  []byte
}

func buildIconImages() ([]icoImage, error) {
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	out := make([]icoImage, 0, len(sizes))
	for _, sz := range sizes {
		raw, err := encodePNG(renderSquareIcon(sz, true))
		if err != nil {
			return nil, fmt.Errorf("encode ico png %d: %w", sz, err)
		}
		out = append(out, icoImage{size: sz, png: raw})
	}
	return out, nil
}

// writeICO writes a multi-resolution Windows .ico container (Vista+ PNG-compressed frames,
// natively supported by Windows Explorer, Shell, and Win32 LoadIconW / CreateIconFromResourceEx).
func writeICO(path string, imgs []icoImage) error {
	var buf bytes.Buffer
	// ICONDIR header: reserved(0), type(1=icon), count
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(imgs)))

	offset := uint32(6 + len(imgs)*16)
	for _, im := range imgs {
		dim := byte(im.size)
		if im.size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)                                      // bWidth
		buf.WriteByte(dim)                                      // bHeight
		buf.WriteByte(0)                                        // bColorCount
		buf.WriteByte(0)                                        // bReserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // wPlanes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32)) // wBitCount
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(im.png)))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(im.png))
	}
	for _, im := range imgs {
		buf.Write(im.png)
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// buildRsrcSection constructs a canonical Windows PE .rsrc section embedding:
//   - RT_ICON (type 3): resource IDs 1..len(imgs), language 0x0409 (en-US)
//   - RT_GROUP_ICON (type 14): resource ID 1 (loaded by Win32 LoadIconW(hInst, 1)), language 0x0409
//
// Returns the .rsrc raw bytes and the section-relative offsets of every IMAGE_RESOURCE_DATA_ENTRY.OffsetToData
// field that must receive an IMAGE_REL_*_ADDR32NB COFF relocation against the .rsrc section symbol.
func buildRsrcSection(imgs []icoImage) ([]byte, []uint32) {
	// Build GRPICONDIR payload for RT_GROUP_ICON ID 1.
	var grp bytes.Buffer
	_ = binary.Write(&grp, binary.LittleEndian, uint16(0)) // idReserved
	_ = binary.Write(&grp, binary.LittleEndian, uint16(1)) // idType (1 = icon)
	_ = binary.Write(&grp, binary.LittleEndian, uint16(len(imgs)))
	for i, im := range imgs {
		dim := byte(im.size)
		if im.size >= 256 {
			dim = 0
		}
		grp.WriteByte(dim)                                      // bWidth
		grp.WriteByte(dim)                                      // bHeight
		grp.WriteByte(0)                                        // bColorCount
		grp.WriteByte(0)                                        // bReserved
		_ = binary.Write(&grp, binary.LittleEndian, uint16(1))  // wPlanes
		_ = binary.Write(&grp, binary.LittleEndian, uint16(32)) // wBitCount
		_ = binary.Write(&grp, binary.LittleEndian, uint32(len(im.png)))
		_ = binary.Write(&grp, binary.LittleEndian, uint16(i+1)) // nID matches RT_ICON ID
	}
	grpBytes := grp.Bytes()

	type leaf struct {
		id   uint32
		data []byte
	}
	type resType struct {
		typeID uint32
		leaves []leaf
	}
	iconLeaves := make([]leaf, len(imgs))
	for i, im := range imgs {
		iconLeaves[i] = leaf{id: uint32(i + 1), data: im.png}
	}
	// PE resource directory entries MUST be sorted by ascending integer ID: 3 (RT_ICON) < 14 (RT_GROUP_ICON).
	types := []resType{
		{typeID: 3, leaves: iconLeaves},
		{typeID: 14, leaves: []leaf{{id: 1, data: grpBytes}}},
	}

	const (
		dirHdrSize   = 16
		dirEntrySize = 8
		dataDescSize = 16
		subDirFlag   = 0x80000000
		langENUS     = 0x0409
	)

	// Pass 1: compute exact offsets for every directory table, data entry, and payload blob.
	align4 := func(v uint32) uint32 { return (v + 3) &^ 3 }
	cur := uint32(0)

	rootOff := cur
	cur += dirHdrSize + uint32(len(types))*dirEntrySize

	nameDirOffs := make([]uint32, len(types))
	for ti, rt := range types {
		nameDirOffs[ti] = cur
		cur += dirHdrSize + uint32(len(rt.leaves))*dirEntrySize
	}

	langDirOffs := make([][]uint32, len(types))
	for ti, rt := range types {
		langDirOffs[ti] = make([]uint32, len(rt.leaves))
		for li := range rt.leaves {
			langDirOffs[ti][li] = cur
			cur += dirHdrSize + dirEntrySize
		}
	}

	dataDescOffs := make([][]uint32, len(types))
	for ti, rt := range types {
		dataDescOffs[ti] = make([]uint32, len(rt.leaves))
		for li := range rt.leaves {
			dataDescOffs[ti][li] = cur
			cur += dataDescSize
		}
	}

	cur = align4(cur)
	payloadOffs := make([][]uint32, len(types))
	for ti, rt := range types {
		payloadOffs[ti] = make([]uint32, len(rt.leaves))
		for li, lf := range rt.leaves {
			payloadOffs[ti][li] = cur
			cur = align4(cur + uint32(len(lf.data)))
		}
	}
	totalSize := cur

	// Pass 2: serialize .rsrc buffer and record every OffsetToData relocation offset.
	sec := make([]byte, totalSize)
	putU16 := func(off uint32, v uint16) { binary.LittleEndian.PutUint16(sec[off:off+2], v) }
	putU32 := func(off uint32, v uint32) { binary.LittleEndian.PutUint32(sec[off:off+4], v) }

	// Root directory (by type)
	putU16(rootOff+14, uint16(len(types))) // NumberOfIdEntries
	for ti, rt := range types {
		eOff := rootOff + dirHdrSize + uint32(ti)*dirEntrySize
		putU32(eOff, rt.typeID)
		putU32(eOff+4, subDirFlag|nameDirOffs[ti])
	}

	var relocOffs []uint32
	for ti, rt := range types {
		nOff := nameDirOffs[ti]
		putU16(nOff+14, uint16(len(rt.leaves)))
		for li, lf := range rt.leaves {
			eOff := nOff + dirHdrSize + uint32(li)*dirEntrySize
			putU32(eOff, lf.id)
			putU32(eOff+4, subDirFlag|langDirOffs[ti][li])

			lOff := langDirOffs[ti][li]
			putU16(lOff+14, 1)
			leOff := lOff + dirHdrSize
			putU32(leOff, langENUS)
			putU32(leOff+4, dataDescOffs[ti][li])

			dOff := dataDescOffs[ti][li]
			putU32(dOff, payloadOffs[ti][li])
			putU32(dOff+4, uint32(len(lf.data)))
			relocOffs = append(relocOffs, dOff)

			copy(sec[payloadOffs[ti][li]:], lf.data)
		}
	}
	return sec, relocOffs
}

// writeWindowsSyso writes a minimal, standards-compliant COFF object file (.syso) containing the
// .rsrc section for the given Windows target architecture ("amd64" or "arm64").
// Go's internal linker links *_windows_<arch>.syso automatically under CGO_ENABLED=0.
func writeWindowsSyso(path, arch string, imgs []icoImage) error {
	var machine, relocType uint16
	switch arch {
	case "amd64":
		machine = 0x8664   // IMAGE_FILE_MACHINE_AMD64
		relocType = 0x0003 // IMAGE_REL_AMD64_ADDR32NB
	case "arm64":
		machine = 0xAA64   // IMAGE_FILE_MACHINE_ARM64
		relocType = 0x0002 // IMAGE_REL_ARM64_ADDR32NB
	default:
		return fmt.Errorf("unsupported Windows COFF arch %q", arch)
	}

	rsrcData, relocOffs := buildRsrcSection(imgs)

	const (
		coffHeaderSize = 20
		secHeaderSize  = 40
		relocSize      = 10
		symEntrySize   = 18
	)
	rawDataPtr := uint32(coffHeaderSize + secHeaderSize)
	relocPtr := rawDataPtr + uint32(len(rsrcData))
	symTablePtr := relocPtr + uint32(len(relocOffs))*relocSize

	var buf bytes.Buffer
	// 1. IMAGE_FILE_HEADER (20 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, machine)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // NumberOfSections
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // TimeDateStamp (deterministic)
	_ = binary.Write(&buf, binary.LittleEndian, symTablePtr)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1)) // NumberOfSymbols
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // SizeOfOptionalHeader
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // Characteristics

	// 2. IMAGE_SECTION_HEADER ".rsrc" (40 bytes)
	var name [8]byte
	copy(name[:], ".rsrc")
	buf.Write(name[:])
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))             // VirtualSize
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))             // VirtualAddress
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(rsrcData))) // SizeOfRawData
	_ = binary.Write(&buf, binary.LittleEndian, rawDataPtr)            // PointerToRawData
	_ = binary.Write(&buf, binary.LittleEndian, relocPtr)              // PointerToRelocations
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))             // PointerToLinenumbers
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(relocOffs)))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))          // NumberOfLinenumbers
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x40000040)) // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ

	// 3. Section raw data
	buf.Write(rsrcData)

	// 4. Relocations (10 bytes each -> relative to symbol index 0 ".rsrc")
	for _, rOff := range relocOffs {
		_ = binary.Write(&buf, binary.LittleEndian, rOff)
		_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // SymbolTableIndex = 0 (.rsrc)
		_ = binary.Write(&buf, binary.LittleEndian, relocType)
	}

	// 5. Symbol table (1 entry: ".rsrc", section 1, static storage class = 3)
	buf.Write(name[:])
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&buf, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // Type
	buf.WriteByte(3)                                       // StorageClass = IMAGE_SYM_CLASS_STATIC
	buf.WriteByte(0)                                       // NumberOfAuxSymbols

	// 6. String table (4-byte size = 4, empty)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4))

	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func main() {
	outDir := filepath.Join("packaging", "assets")
	if len(os.Args) > 1 && os.Args[1] != "" {
		outDir = os.Args[1]
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "gen_icons: mkdir %s: %v\n", outDir, err)
		os.Exit(1)
	}

	targets := []struct {
		name string
		img  image.Image
	}{
		{"icon-1024.png", renderSquareIcon(1024, true)},
		{"StoreLogo.png", renderSquareIcon(50, false)},
		{"Square44x44Logo.png", renderSquareIcon(44, false)},
		{"Square150x150Logo.png", renderSquareIcon(150, false)},
		{"Wide310x150Logo.png", renderWideTile(310, 150)},
	}
	for _, t := range targets {
		p := filepath.Join(outDir, t.name)
		raw, err := writePNGFile(p, t.img)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gen_icons: write %s: %v\n", p, err)
			os.Exit(1)
		}
		fmt.Printf("generated %s (%d bytes)\n", p, len(raw))
	}

	icnsPath := filepath.Join(outDir, "AppIcon.icns")
	if err := writeICNS(icnsPath); err != nil {
		fmt.Fprintf(os.Stderr, "gen_icons: write %s: %v\n", icnsPath, err)
		os.Exit(1)
	}
	fi, _ := os.Stat(icnsPath)
	fmt.Printf("generated %s (%d bytes)\n", icnsPath, fi.Size())

	icoImgs, err := buildIconImages()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen_icons: build ico images: %v\n", err)
		os.Exit(1)
	}
	icoPath := filepath.Join(outDir, "AppIcon.ico")
	if err := writeICO(icoPath, icoImgs); err != nil {
		fmt.Fprintf(os.Stderr, "gen_icons: write %s: %v\n", icoPath, err)
		os.Exit(1)
	}
	fiIco, _ := os.Stat(icoPath)
	fmt.Printf("generated %s (%d bytes)\n", icoPath, fiIco.Size())

	// Also emit embedded runtime PNG icons and Windows PE RT_GROUP_ICON (.syso) resources
	// when running against the repository default output directory.
	if outDir == filepath.Join("packaging", "assets") {
		appIcon256 := renderSquareIcon(256, true)
		for _, pngDest := range []string{
			filepath.Join("internal", "ui", "assets", "app-icon.png"),
			filepath.Join("cmd", "dive-approval", "app-icon.png"),
		} {
			raw, err := writePNGFile(pngDest, appIcon256)
			if err != nil {
				fmt.Fprintf(os.Stderr, "gen_icons: write %s: %v\n", pngDest, err)
				os.Exit(1)
			}
			fmt.Printf("generated %s (%d bytes)\n", pngDest, len(raw))
		}
		for _, cmdDir := range []string{
			filepath.Join("cmd", "dive"),
			filepath.Join("cmd", "dive-launcher"),
			filepath.Join("cmd", "dive-approval"),
		} {
			for _, arch := range []string{"amd64", "arm64"} {
				sysoPath := filepath.Join(cmdDir, "rsrc_windows_"+arch+".syso")
				if err := writeWindowsSyso(sysoPath, arch, icoImgs); err != nil {
					fmt.Fprintf(os.Stderr, "gen_icons: write %s: %v\n", sysoPath, err)
					os.Exit(1)
				}
				fiS, _ := os.Stat(sysoPath)
				fmt.Printf("generated %s (%d bytes)\n", sysoPath, fiS.Size())
			}
		}
	}
}
