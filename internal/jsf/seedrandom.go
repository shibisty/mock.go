package jsf

// SeedRandom returns seedrandom 3.0.5's default generator (ARC4) for a string seed, the
// generator Prism gives json-schema-faker for --seed: the same seed gives the same
// sequence of numbers in [0, 1) as seedrandom(seed) in JavaScript. The seed is read as
// UTF-16 code units, as JavaScript strings are.
func SeedRandom(seed string) func() float64 {
	const (
		width        = 256
		chunks       = 6
		mask         = width - 1
		startdenom   = 281474976710656.0  // 256^6
		significance = 4503599627370496.0 // 2^52
		overflow     = significance * 2
	)
	// mixkey(flatten(seed, 3), key)
	var key []int
	smear := 0
	units := utf16Units(seed)
	for j := 0; j < len(units); j++ {
		idx := mask & j
		for len(key) <= idx {
			key = append(key, -1) // a hole: undefined
		}
		k := key[idx]
		mixed := 0 // undefined * 19 is NaN, which ToInt32 makes 0
		if k >= 0 {
			mixed = k * 19
		}
		smear ^= mixed
		key[idx] = mask & (smear + int(units[j]))
	}
	keyAt := func(i int) int {
		if k := key[i]; k >= 0 {
			return k
		}
		return 0
	}
	// ARC4
	keylen := len(key)
	if keylen == 0 {
		key = []int{0}
		keylen = 1
	}
	var s [width]int
	for i := range s {
		s[i] = i
	}
	j := 0
	for i := 0; i < width; i++ {
		t := s[i]
		j = mask & (j + keyAt(i%keylen) + t)
		s[i] = s[j]
		s[j] = t
	}
	ai, aj := 0, 0
	g := func(count int) float64 {
		r := 0.0
		for ; count > 0; count-- {
			ai = mask & (ai + 1)
			t := s[ai]
			aj = mask & (aj + t)
			s[ai] = s[aj]
			s[aj] = t
			r = float64(r*width) + float64(s[mask&(s[ai]+s[aj])]) // no FMA on arm64
		}
		return r
	}
	g(width) // RC4-drop[256]
	return func() float64 {
		n := g(chunks)
		d := startdenom
		x := 0.0
		for n < significance {
			n = (n + x) * width
			d *= width
			x = g(1)
		}
		for n >= overflow {
			n /= 2
			d /= 2
			x = float64(uint32(x) >> 1)
		}
		return (n + x) / d
	}
}

func utf16Units(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xd800+(r>>10)), uint16(0xdc00+(r&0x3ff)))
			continue
		}
		out = append(out, uint16(r))
	}
	return out
}
