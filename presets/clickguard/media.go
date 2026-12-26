package clickguard

import (
	"bytes"
	_ "embed"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"time"
)

// sampleVideo is a 2-second clip, H.264 + AAC with no metadata, as the API serves
// portfolio videos (made with ffmpeg's testsrc2 and sine sources).
//
//go:embed video.mp4
var sampleVideo []byte

// maxCachedPhotos bounds the photos kept drawn (tokens are the client's).
const maxCachedPhotos = 256

// mediaTime is the Last-Modified of photos and videos.
var mediaTime = time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)

// photo answers GET /photos/{token}.jpg: a JPEG 1600 px wide, or 640 with size=thumb,
// with no metadata, cached for a day.
func (m *Mock) photo(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		m.prism.ServeHTTP(w, r)
		return
	}
	size := r.URL.Query().Get("size")
	if _, set := r.URL.Query()["size"]; set && size != "full" && size != "thumb" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []fieldDetail{{
			Type: "string_pattern_mismatch", Loc: []any{"query", "size"}, Msg: "String should match pattern '^(full|thumb)$'",
			Input: size, Ctx: map[string]any{"pattern": "^(full|thumb)$"},
		}}})
		return
	}
	width := 1600
	if size == "thumb" {
		width = 640
	}
	key := token + "|" + size
	b, ok := m.photos.Load(key)
	if !ok {
		b = makePhoto(token, width)
		if m.photoCount.Add(1) <= maxCachedPhotos {
			b, _ = m.photos.LoadOrStore(key, b)
		}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, "", mediaTime, bytes.NewReader(b.([]byte)))
}

// makePhoto draws a photo for token: a 4:3 gradient in colours of the token's own.
func makePhoto(token string, width int) []byte {
	h := fnv.New32a()
	h.Write([]byte(token))
	sum := h.Sum32()
	c1 := color.RGBA{uint8(sum), uint8(sum >> 8), uint8(sum >> 16), 255}
	c2 := color.RGBA{255 - c1.R/2, 255 - c1.G/2, 255 - c1.B/2, 255}
	height := width * 3 / 4
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			t := (x + y) * 255 / (width + height)
			mix := func(a, b uint8) uint8 { return uint8((int(a)*(255-t) + int(b)*t) / 255) }
			img.Pix[img.PixOffset(x, y)+0] = mix(c1.R, c2.R)
			img.Pix[img.PixOffset(x, y)+1] = mix(c1.G, c2.G)
			img.Pix[img.PixOffset(x, y)+2] = mix(c1.B, c2.B)
			img.Pix[img.PixOffset(x, y)+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// video answers GET /videos/{token}.mp4: the sample clip, with range requests (206, 416).
func (m *Mock) video(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		m.prism.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, "", mediaTime, bytes.NewReader(sampleVideo))
}
