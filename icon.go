package main

import "math"

const trayIconSize = 32

// renderTrayIconRGBA synthesizes a crisp 32x32 4x4-supersampled RGBA tray icon:
// a dark rounded tile, Plex gold chevron `>`, optional active-stream pip, and a
// bottom-right status dot (green=accessible, amber=local-only, red=offline).
func renderTrayIconRGBA(state RemoteState, streams int) []byte {
	const size = trayIconSize
	pixels := make([]byte, size*size*4)

	var dotR, dotG, dotB float64
	switch state {
	case RemoteAccessible:
		dotR, dotG, dotB = 0x22, 0xC5, 0x5E // green
	case RemoteLocalOnly:
		dotR, dotG, dotB = 0xF5, 0x9E, 0x0B // amber
	default:
		dotR, dotG, dotB = 0xEF, 0x44, 0x44 // red
	}
	showStreamPip := streams > 0 && (state == RemoteAccessible || state == RemoteLocalOnly)

	const ss = 4
	const invSamples = 1.0 / float64(ss*ss)

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var accR, accG, accB, accA float64

			for sy := 0; sy < ss; sy++ {
				y := float64(py) + (float64(sy)+0.5)/float64(ss)
				for sx := 0; sx < ss; sx++ {
					x := float64(px) + (float64(sx)+0.5)/float64(ss)

					r, g, b, a := 0.0, 0.0, 0.0, 0.0

					// 1. Dark rounded square background: [1.5, 30.5] x [1.5, 30.5], radius 6.5
					dTile := sdRoundedBox(x-16.0, y-16.0, 14.5, 14.5, 6.5)
					if dTile <= 0 {
						if dTile > -1.3 {
							r, g, b, a = 0x31, 0x38, 0x49, 1.0
						} else {
							r, g, b, a = 0x17, 0x1B, 0x22, 1.0
						}
					}

					// 2. Plex gold chevron `>` (#E5A00D)
					if pointInPlexChevron(x, y) {
						r, g, b, a = 0xE5, 0xA0, 0x0D, 1.0
					}

					// 3. Optional active-stream indicator pip at top-right (25.5, 6.5)
					if showStreamPip {
						dx := x - 25.5
						dy := y - 6.5
						dist := math.Hypot(dx, dy)
						if dist <= 4.0 {
							if dist <= 2.7 {
								r, g, b, a = 0x38, 0xBD, 0xF8, 1.0
							} else {
								r, g, b, a = 0x14, 0x17, 0x1D, 1.0
							}
						}
					}

					// 4. Bottom-right status dot at (24.5, 24.5) with crisp dark cutout halo
					{
						dx := x - 24.5
						dy := y - 24.5
						dist := math.Hypot(dx, dy)
						if dist <= 6.8 {
							if dist <= 5.0 {
								r, g, b, a = dotR, dotG, dotB, 1.0
							} else {
								r, g, b, a = 0x14, 0x17, 0x1D, 1.0
							}
						}
					}

					accR += r * a
					accG += g * a
					accB += b * a
					accA += a
				}
			}

			alpha := accA * invSamples
			idx := (py*size + px) * 4
			if alpha > 0.001 {
				pixels[idx+0] = clampByte(accR / accA)
				pixels[idx+1] = clampByte(accG / accA)
				pixels[idx+2] = clampByte(accB / accA)
				pixels[idx+3] = clampByte(alpha * 255.0)
			}
		}
	}
	return pixels
}

// rgbaToBGRA converts RGBA bytes to Windows DIB BGRA byte order.
func rgbaToBGRA(rgba []byte) []byte {
	out := make([]byte, len(rgba))
	for i := 0; i+3 < len(rgba); i += 4 {
		out[i+0] = rgba[i+2] // B
		out[i+1] = rgba[i+1] // G
		out[i+2] = rgba[i+0] // R
		out[i+3] = rgba[i+3] // A
	}
	return out
}

// rgbaToARGB converts RGBA bytes to Freedesktop StatusNotifierItem ARGB32 (network byte order).
func rgbaToARGB(rgba []byte) []byte {
	out := make([]byte, len(rgba))
	for i := 0; i+3 < len(rgba); i += 4 {
		out[i+0] = rgba[i+3] // A
		out[i+1] = rgba[i+0] // R
		out[i+2] = rgba[i+1] // G
		out[i+3] = rgba[i+2] // B
	}
	return out
}

func sdRoundedBox(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

func pointInPlexChevron(x, y float64) bool {
	if y < 6.5 || y > 24.5 {
		return false
	}
	dy := math.Abs(y - 15.5)
	rightEdge := 22.0 - dy*0.80
	leftEdge := rightEdge - 5.8
	return x >= leftEdge && x <= rightEdge
}

func clampByte(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(v + 0.5)
}
