package opengraph

import (
	"hash/fnv"
	"math"
	"strconv"
	"strings"
)

// ParseColor parses a CSS/HTML colour string (#RGB, #RGBA, #RRGGBB, #RRGGBBAA,
// bare 6-digit hex, rgb()/rgba(), hsl()/hsla(), or CSS named colour) into a
// 24-bit RGB integer (0x000000..0xFFFFFF) suitable for Discord embeds.
func ParseColor(raw string) (int, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, false
	}

	switch s {
	case "transparent", "currentcolor", "inherit", "initial", "unset", "none", "auto":
		return 0, false
	}

	if strings.HasPrefix(s, "#") {
		return parseHexColor(s[1:])
	}

	if strings.HasPrefix(s, "rgb(") || strings.HasPrefix(s, "rgba(") {
		openIdx := strings.IndexByte(s, '(')
		if strings.HasSuffix(s, ")") && openIdx > 0 {
			return parseRGBFunc(s[openIdx+1 : len(s)-1])
		}
		return 0, false
	}

	if strings.HasPrefix(s, "hsl(") || strings.HasPrefix(s, "hsla(") {
		openIdx := strings.IndexByte(s, '(')
		if strings.HasSuffix(s, ")") && openIdx > 0 {
			return parseHSLFunc(s[openIdx+1 : len(s)-1])
		}
		return 0, false
	}

	if named, ok := cssNamedColors[s]; ok {
		return named, true
	}

	// Some pages emit bare 6-character hex in theme-color (e.g. "ff6600").
	if len(s) == 6 && isHexString(s) {
		return parseHexColor(s)
	}

	return 0, false
}

// IsNeutralColor reports whether a 24-bit colour is pure white or pure black,
// allowing callers to prefer richer brand hints when multiple hints exist.
func IsNeutralColor(c int) bool {
	return c == 0x000000 || c == 0xFFFFFF
}

// DeterministicColor derives a consistent, vibrant 24-bit RGB accent colour
// from an arbitrary source string (such as a feed domain or title).
func DeterministicColor(seed string) int {
	seed = strings.TrimSpace(strings.ToLower(seed))
	if seed == "" {
		return 0x5865F2 // Discord Blurple
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	hue := float64(h.Sum32() % 360)
	r, g, b := hslToRGB(hue, 0.65, 0.54)
	return (r << 16) | (g << 8) | b
}

func parseHexColor(hexStr string) (int, bool) {
	switch len(hexStr) {
	case 3, 4:
		r, ok1 := parseHexNibble(hexStr[0])
		g, ok2 := parseHexNibble(hexStr[1])
		b, ok3 := parseHexNibble(hexStr[2])
		if !ok1 || !ok2 || !ok3 {
			return 0, false
		}
		if len(hexStr) == 4 {
			a, ok4 := parseHexNibble(hexStr[3])
			if !ok4 || a == 0 {
				return 0, false
			}
		}
		return ((r * 17) << 16) | ((g * 17) << 8) | (b * 17), true
	case 6, 8:
		v, err := strconv.ParseUint(hexStr[:6], 16, 32)
		if err != nil {
			return 0, false
		}
		if len(hexStr) == 8 {
			alpha, err := strconv.ParseUint(hexStr[6:8], 16, 8)
			if err != nil || alpha == 0 {
				return 0, false
			}
		}
		return int(v), true
	default:
		return 0, false
	}
}

func parseHexNibble(b byte) (int, bool) {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0'), true
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10, true
	default:
		return 0, false
	}
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		if _, ok := parseHexNibble(s[i]); !ok {
			return false
		}
	}
	return true
}

func splitColorArgs(body string) ([]string, string, bool) {
	var alphaPart string
	if slashIdx := strings.IndexByte(body, '/'); slashIdx >= 0 {
		alphaPart = strings.TrimSpace(body[slashIdx+1:])
		body = body[:slashIdx]
	}
	var parts []string
	if strings.Contains(body, ",") {
		rawParts := strings.Split(body, ",")
		for _, p := range rawParts {
			parts = append(parts, strings.TrimSpace(p))
		}
		if len(parts) == 4 && alphaPart == "" {
			alphaPart = parts[3]
			parts = parts[:3]
		}
	} else {
		parts = strings.Fields(body)
	}
	if len(parts) != 3 {
		return nil, "", false
	}
	return parts, alphaPart, true
}

func checkAlphaNonZero(alpha string) bool {
	if alpha == "" {
		return true
	}
	if strings.HasSuffix(alpha, "%") {
		pct, err := strconv.ParseFloat(strings.TrimSuffix(alpha, "%"), 64)
		return err == nil && pct > 0
	}
	v, err := strconv.ParseFloat(alpha, 64)
	return err == nil && v > 0
}

func parseRGBFunc(body string) (int, bool) {
	parts, alpha, ok := splitColorArgs(body)
	if !ok || !checkAlphaNonZero(alpha) {
		return 0, false
	}
	r, ok1 := parseRGBChannel(parts[0])
	g, ok2 := parseRGBChannel(parts[1])
	b, ok3 := parseRGBChannel(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return 0, false
	}
	return (r << 16) | (g << 8) | b, true
}

func parseRGBChannel(s string) (int, bool) {
	if strings.HasSuffix(s, "%") {
		pct, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil || math.IsNaN(pct) || math.IsInf(pct, 0) {
			return 0, false
		}
		return clampByte(int(math.Round(pct * 255.0 / 100.0))), true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return clampByte(int(math.Round(v))), true
}

func parseHSLFunc(body string) (int, bool) {
	parts, alpha, ok := splitColorArgs(body)
	if !ok || !checkAlphaNonZero(alpha) {
		return 0, false
	}
	hue, ok1 := parseHueDegrees(parts[0])
	sat, ok2 := parseUnitPercent(parts[1])
	light, ok3 := parseUnitPercent(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return 0, false
	}
	r, g, b := hslToRGB(hue, sat, light)
	return (r << 16) | (g << 8) | b, true
}

func parseHueDegrees(s string) (float64, bool) {
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "deg"):
		s = strings.TrimSuffix(s, "deg")
	case strings.HasSuffix(s, "rad"):
		s = strings.TrimSuffix(s, "rad")
		mult = 180.0 / math.Pi
	case strings.HasSuffix(s, "turn"):
		s = strings.TrimSuffix(s, "turn")
		mult = 360.0
	case strings.HasSuffix(s, "grad"):
		s = strings.TrimSuffix(s, "grad")
		mult = 0.9
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	deg := math.Mod(v*mult, 360.0)
	if deg < 0 {
		deg += 360.0
	}
	return deg, true
}

func parseUnitPercent(s string) (float64, bool) {
	if !strings.HasSuffix(s, "%") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return v / 100.0, true
}

func hslToRGB(h, s, l float64) (int, int, int) {
	c := (1.0 - math.Abs(2.0*l-1.0)) * s
	x := c * (1.0 - math.Abs(math.Mod(h/60.0, 2.0)-1.0))
	m := l - c/2.0

	var r1, g1, b1 float64
	switch {
	case h < 60:
		r1, g1, b1 = c, x, 0
	case h < 120:
		r1, g1, b1 = x, c, 0
	case h < 180:
		r1, g1, b1 = 0, c, x
	case h < 240:
		r1, g1, b1 = 0, x, c
	case h < 300:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}

	return clampByte(int(math.Round((r1 + m) * 255.0))),
		clampByte(int(math.Round((g1 + m) * 255.0))),
		clampByte(int(math.Round((b1 + m) * 255.0)))
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

var cssNamedColors = map[string]int{
	"aliceblue":            0xF0F8FF,
	"antiquewhite":         0xFAEBD7,
	"aqua":                 0x00FFFF,
	"aquamarine":           0x7FFFD4,
	"azure":                0xF0FFFF,
	"beige":                0xF5F5DC,
	"bisque":               0xFFE4C4,
	"black":                0x000000,
	"blanchedalmond":       0xFFEBCD,
	"blue":                 0x0000FF,
	"blueviolet":           0x8A2BE2,
	"brown":                0xA52A2A,
	"burlywood":            0xDEB887,
	"cadetblue":            0x5F9EA0,
	"chartreuse":           0x7FFF00,
	"chocolate":            0xD2691E,
	"coral":                0xFF7F50,
	"cornflowerblue":       0x6495ED,
	"cornsilk":             0xFFF8DC,
	"crimson":              0xDC143C,
	"cyan":                 0x00FFFF,
	"darkblue":             0x00008B,
	"darkcyan":             0x008B8B,
	"darkgoldenrod":        0xB8860B,
	"darkgray":             0xA9A9A9,
	"darkgreen":            0x006400,
	"darkgrey":             0xA9A9A9,
	"darkkhaki":            0xBDB76B,
	"darkmagenta":          0x8B008B,
	"darkolivegreen":       0x556B2F,
	"darkorange":           0xFF8C00,
	"darkorchid":           0x9932CC,
	"darkred":              0x8B0000,
	"darksalmon":           0xE9967A,
	"darkseagreen":         0x8FBC8F,
	"darkslateblue":        0x483D8B,
	"darkslategray":        0x2F4F4F,
	"darkslategrey":        0x2F4F4F,
	"darkturquoise":        0x00CED1,
	"darkviolet":           0x9400D3,
	"deeppink":             0xFF1493,
	"deepskyblue":          0x00BFFF,
	"dimgray":              0x696969,
	"dimgrey":              0x696969,
	"dodgerblue":           0x1E90FF,
	"firebrick":            0xB22222,
	"floralwhite":          0xFFFAF0,
	"forestgreen":          0x228B22,
	"fuchsia":              0xFF00FF,
	"gainsboro":            0xDCDCDC,
	"ghostwhite":           0xF8F8FF,
	"gold":                 0xFFD700,
	"goldenrod":            0xDAA520,
	"gray":                 0x808080,
	"green":                0x008000,
	"greenyellow":          0xADFF2F,
	"grey":                 0x808080,
	"honeydew":             0xF0FFF0,
	"hotpink":              0xFF69B4,
	"indianred":            0xCD5C5C,
	"indigo":               0x4B0082,
	"ivory":                0xFFFFF0,
	"khaki":                0xF0E68C,
	"lavender":             0xE6E6FA,
	"lavenderblush":        0xFFF0F5,
	"lawngreen":            0x7CFC00,
	"lemonchiffon":         0xFFFACD,
	"lightblue":            0xADD8E6,
	"lightcoral":           0xF08080,
	"lightcyan":            0xE0FFFF,
	"lightgoldenrodyellow": 0xFAFAD2,
	"lightgray":            0xD3D3D3,
	"lightgreen":           0x90EE90,
	"lightgrey":            0xD3D3D3,
	"lightpink":            0xFFB6C1,
	"lightsalmon":          0xFFA07A,
	"lightseagreen":        0x20B2AA,
	"lightskyblue":         0x87CEFA,
	"lightslategray":       0x778899,
	"lightslategrey":       0x778899,
	"lightsteelblue":       0xB0C4DE,
	"lightyellow":          0xFFFFE0,
	"lime":                 0x00FF00,
	"limegreen":            0x32CD32,
	"linen":                0xFAF0E6,
	"magenta":              0xFF00FF,
	"maroon":               0x800000,
	"mediumaquamarine":     0x66CDAA,
	"mediumblue":           0x0000CD,
	"mediumorchid":         0xBA55D3,
	"mediumpurple":         0x9370DB,
	"mediumseagreen":       0x3CB371,
	"mediumslateblue":      0x7B68EE,
	"mediumspringgreen":    0x00FA9A,
	"mediumturquoise":      0x48D1CC,
	"mediumvioletred":      0xC71585,
	"midnightblue":         0x191970,
	"mintcream":            0xF5FFFA,
	"mistyrose":            0xFFE4E1,
	"moccasin":             0xFFE4B5,
	"navajowhite":          0xFFDEAD,
	"navy":                 0x000080,
	"oldlace":              0xFDF5E6,
	"olive":                0x808000,
	"olivedrab":            0x6B8E23,
	"orange":               0xFFA500,
	"orangered":            0xFF4500,
	"orchid":               0xDA70D6,
	"palegoldenrod":        0xEEE8AA,
	"palegreen":            0x98FB98,
	"paleturquoise":        0xAFEEEE,
	"palevioletred":        0xDB7093,
	"papayawhip":           0xFFEFD5,
	"peachpuff":            0xFFDAB9,
	"peru":                 0xCD853F,
	"pink":                 0xFFC0CB,
	"plum":                 0xDDA0DD,
	"powderblue":           0xB0E0E6,
	"purple":               0x800080,
	"rebeccapurple":        0x663399,
	"red":                  0xFF0000,
	"rosybrown":            0xBC8F8F,
	"royalblue":            0x4169E1,
	"saddlebrown":          0x8B4513,
	"salmon":               0xFA8072,
	"sandybrown":           0xF4A460,
	"seagreen":             0x2E8B57,
	"seashell":             0xFFF5EE,
	"sienna":               0xA0522D,
	"silver":               0xC0C0C0,
	"skyblue":              0x87CEEB,
	"slateblue":            0x6A5ACD,
	"slategray":            0x708090,
	"slategrey":            0x708090,
	"snow":                 0xFFFAFA,
	"springgreen":          0x00FF7F,
	"steelblue":            0x4682B4,
	"tan":                  0xD2B48C,
	"teal":                 0x008080,
	"thistle":              0xD8BFD8,
	"tomato":               0xFF6347,
	"turquoise":            0x40E0D0,
	"violet":               0xEE82EE,
	"wheat":                0xF5DEB3,
	"white":                0xFFFFFF,
	"whitesmoke":           0xF5F5F5,
	"yellow":               0xFFFF00,
	"yellowgreen":          0x9ACD32,
}
