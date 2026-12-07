// Package thumbs makes the small pictures of image items and keeps them on
// disk, so that the list shows a picture it has shown before without decoding
// its file again: reading a thumbnail costs a small file, decoding a
// screenshot tens of milliseconds and a bitmap of its full size.
//
// A thumbnail is a file of its own in the folder SetDir names, named after its
// picture's path, holding that path, the size and time of change of the
// picture it was made of, the picture's own size and the pixels. One that no
// longer matches its picture is made again; one whose picture is gone is
// removed (Forget when the history deletes it, Sweep for the rest).
package thumbs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/draw"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// ListSide is the size of the thumbnails of the list: twice the 36 points
// they are drawn at, for sharp screens.
const ListSide = 72

var (
	mu  sync.RWMutex
	dir string
)

// SetDir sets the folder of the thumbnails; "" keeps none on disk (tests and
// programs that only read the history).
func SetDir(d string) {
	mu.Lock()
	dir = d
	mu.Unlock()
}

// Enabled tells that thumbnails are kept on disk.
func Enabled() bool { return folder() != "" }

func folder() string {
	mu.RLock()
	defer mu.RUnlock()
	return dir
}

const magic = "KTH1"

// header: magic, source size, source time of change (ns), source width and
// height, thumbnail width and height, length of the source path; then the
// path and the premultiplied RGBA pixels.
const headerLen = 4 + 8 + 8 + 4*4 + 2

func nameOf(src string) string {
	h := sha256.Sum256([]byte(filepath.Clean(src)))
	return hex.EncodeToString(h[:16])
}

func fileOf(d, src string, side int) string {
	return filepath.Join(d, nameOf(src)+"-"+strconv.Itoa(side)+".kth")
}

// Load returns the thumbnail of src kept on disk, and the size of src, when
// there is one that was made of src as it is now.
func Load(src string, side int) (*image.RGBA, int, int, bool) {
	d := folder()
	if d == "" || src == "" {
		return nil, 0, 0, false
	}
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() {
		return nil, 0, 0, false
	}
	data, err := os.ReadFile(fileOf(d, src, side))
	if err != nil {
		return nil, 0, 0, false
	}
	h, err := parse(data)
	if err != nil || h.path != filepath.Clean(src) || h.size != st.Size() || h.mtime != st.ModTime().UnixNano() {
		return nil, 0, 0, false
	}
	if h.w > side || h.h > side {
		return nil, 0, 0, false
	}
	img := &image.RGBA{Pix: h.pix, Stride: 4 * h.w, Rect: image.Rect(0, 0, h.w, h.h)}
	return img, h.ow, h.oh, true
}

type header struct {
	size, mtime  int64
	ow, oh, w, h int
	path         string
	pix          []byte
}

func parse(data []byte) (header, error) {
	var h header
	if len(data) < headerLen || string(data[:4]) != magic {
		return h, errors.New("thumbs: not a thumbnail")
	}
	le := binary.LittleEndian
	h.size = int64(le.Uint64(data[4:]))
	h.mtime = int64(le.Uint64(data[12:]))
	h.ow, h.oh = int(le.Uint32(data[20:])), int(le.Uint32(data[24:]))
	h.w, h.h = int(le.Uint32(data[28:])), int(le.Uint32(data[32:]))
	n := int(le.Uint16(data[36:]))
	rest := data[headerLen:]
	if h.w <= 0 || h.h <= 0 || h.w > 4096 || h.h > 4096 || len(rest) != n+4*h.w*h.h {
		return h, errors.New("thumbs: cut off")
	}
	h.path, h.pix = string(rest[:n]), rest[n:]
	return h, nil
}

// Source is a picture as it was before it was read for its thumbnail: Store
// keeps the thumbnail only if the picture is still that one, and was not
// forgotten since its thumbnail was asked for.
type Source struct {
	path        string
	mark        uint64
	size, mtime int64
}

// Begin notes src before it is read for its thumbnail. mark is what Mark
// returned before src was found among the pictures (in the history), so that
// a picture deleted since does not get a thumbnail back. false: src cannot be
// read.
func Begin(src string, mark uint64) (Source, bool) {
	if src == "" {
		return Source{}, false
	}
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() {
		return Source{}, false
	}
	return Source{path: filepath.Clean(src), mark: mark, size: st.Size(), mtime: st.ModTime().UnixNano()}, true
}

// Store keeps img, the thumbnail of src (whose own size is ow×oh), on disk.
// It does nothing when thumbnails are not kept, img is not a thumbnail of
// side, the picture changed since Begin (the pixels would be of another
// picture), or the picture was forgotten since the mark Begin was given; a
// thumbnail that cannot be written is made again next time.
func Store(src Source, side int, img *image.RGBA, ow, oh int) {
	d := folder()
	if d == "" || src.path == "" || img == nil {
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > side || h > side {
		return
	}
	path := src.path
	if len(path) > 0xffff {
		return
	}
	var out bytes.Buffer
	out.Grow(headerLen + len(path) + 4*w*h)
	out.WriteString(magic)
	le := binary.LittleEndian
	var buf [8]byte
	le.PutUint64(buf[:], uint64(src.size))
	out.Write(buf[:])
	le.PutUint64(buf[:], uint64(src.mtime))
	out.Write(buf[:])
	for _, v := range []int{ow, oh, w, h} {
		le.PutUint32(buf[:4], uint32(v))
		out.Write(buf[:4])
	}
	le.PutUint16(buf[:2], uint16(len(path)))
	out.Write(buf[:2])
	out.WriteString(path)
	for y := 0; y < h; y++ {
		i := img.PixOffset(b.Min.X, b.Min.Y+y)
		out.Write(img.Pix[i : i+4*w])
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return
	}
	// To a side file first: a write that stops half way must not leave a
	// thumbnail that looks whole; parse refuses one that is cut off anyway.
	tmp, err := os.CreateTemp(d, ".part-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(out.Bytes())
	cerr := tmp.Close()
	if werr != nil || cerr != nil || !publish(src, tmp.Name(), fileOf(d, path, side)) {
		os.Remove(tmp.Name())
	}
}

// publish puts the thumbnail written to tmp in its place, unless its picture
// changed or was forgotten meanwhile. No lock is held while the disk is used
// (a picture on a network share can take long to answer): it renames first
// and looks whether the picture was forgotten after, and Forget notes the
// path before it removes the file. Whichever comes first, a thumbnail of a
// forgotten picture does not stay; at worst a newer thumbnail of a picture
// copied again is removed with it, and is made again.
func publish(src Source, tmp, dst string) bool {
	if gone(src) {
		return false
	}
	// The pixels are of the picture as Begin found it, and so is the header:
	// a picture changed after this check makes a thumbnail that Load and
	// Sweep tell from it. This only saves keeping one known to be stale.
	now, ok := Begin(src.path, src.mark)
	if !ok || now.size != src.size || now.mtime != src.mtime {
		return false
	}
	if os.Rename(tmp, dst) != nil {
		return false
	}
	if gone(src) {
		os.Remove(dst)
	}
	return true
}

var (
	gen    atomic.Uint64     // how many times Forget was called
	goneMu sync.Mutex        // held for map lookups only, never for the disk
	goneAt map[string]uint64 // the gen of the last Forget of each path
)

// gone tells that src was forgotten after its mark.
func gone(src Source) bool {
	goneMu.Lock()
	defer goneMu.Unlock()
	return goneAt[src.path] > src.mark
}

// Mark returns what to pass to Begin: call it before reading which pictures
// to make thumbnails of (the history). A picture forgotten after it gets no
// thumbnail made for that reading. It does not wait for anything.
func Mark() uint64 { return gen.Load() }

// Make shrinks img, the picture of src, and keeps the result as the list's
// thumbnail of src. Capture calls it with the picture it just saved, so that
// the list never decodes that file; mark is the Mark taken before the
// picture was given to the history.
func Make(src string, mark uint64, img image.Image) {
	if !Enabled() || img == nil {
		return
	}
	b := img.Bounds()
	if b.Dx()*b.Dy() > maxPixels {
		return
	}
	s, ok := Begin(src, mark)
	if !ok {
		return
	}
	Store(s, ListSide, Shrink(img, ListSide), b.Dx(), b.Dy())
}

// maxPixels matches the largest picture the list decodes for a thumbnail.
const maxPixels = 40_000_000

// Forget removes the thumbnails of src, whose picture was deleted: what was
// copied must not stay behind in a picture of it. A thumbnail of src being
// made, for a reading of the pictures marked before, is dropped too.
//
// It remembers each path it was given for as long as the program runs (a
// path is a few dozen bytes; a run deletes thousands of pictures at most).
func Forget(src string) {
	if src == "" {
		return
	}
	goneMu.Lock()
	if goneAt == nil {
		goneAt = map[string]uint64{}
	}
	goneAt[filepath.Clean(src)] = gen.Add(1)
	goneMu.Unlock()
	// after the path is noted: a publish that renamed before it sees it,
	// or has its file removed here
	if d := folder(); d != "" {
		os.Remove(fileOf(d, src, ListSide)) // the only size kept on disk
	}
}

// Sweep removes the thumbnails whose picture is gone or changed, those of
// pictures keep does not want (the history no longer has them; nil wants
// all), and side files a write left behind. It reads the start of each file
// only. A thumbnail it removes that is still wanted is made again when it is
// shown.
func Sweep(keep func(src string) bool) {
	d := folder()
	if d == "" {
		return
	}
	entries, err := os.ReadDir(d)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(d, e.Name())
		if strings.HasPrefix(e.Name(), ".part-") {
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
				os.Remove(p)
			}
			continue
		}
		if !strings.HasSuffix(e.Name(), ".kth") || !e.Type().IsRegular() {
			continue
		}
		if src, ok := stillValid(p); !ok || (keep != nil && !keep(src)) {
			os.Remove(p)
		}
	}
}

// stillValid tells that the thumbnail in file p matches its picture, which
// it returns.
func stillValid(p string) (string, bool) {
	f, err := os.Open(p)
	if err != nil {
		return "", false
	}
	defer f.Close()
	head := make([]byte, headerLen+0xffff)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if len(head) < headerLen || string(head[:4]) != magic {
		return "", false
	}
	le := binary.LittleEndian
	size, mtime := int64(le.Uint64(head[4:])), int64(le.Uint64(head[12:]))
	ln := int(le.Uint16(head[36:]))
	if len(head) < headerLen+ln {
		return "", false
	}
	src := string(head[headerLen : headerLen+ln])
	if !strings.HasPrefix(filepath.Base(p), nameOf(src)+"-") {
		return "", false
	}
	st, err := os.Stat(src)
	return src, err == nil && st.Mode().IsRegular() && st.Size() == size && st.ModTime().UnixNano() == mtime
}

// Shrink cuts img down to fit maxSide (a picture that is smaller keeps its
// size): each pixel of the result is the average of the pixels it stands
// for, in premultiplied colour. It reads the picture once, a row at a time,
// without converting all of it first.
func Shrink(img image.Image, maxSide int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}
	scale := float64(maxSide) / float64(max(w, h))
	if scale > 1 {
		scale = 1
	}
	tw, th := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	out := image.NewRGBA(image.Rect(0, 0, tw, th))
	// col[sx] is the column of the result that source column sx falls in.
	col := make([]int, w)
	for tx := 0; tx < tw; tx++ {
		x0, x1 := tx*w/tw, max(tx*w/tw+1, (tx+1)*w/tw)
		for sx := x0; sx < x1 && sx < w; sx++ {
			col[sx] = tx
		}
	}
	acc := make([]uint32, 4*tw)
	cnt := make([]uint32, tw)
	rgba, direct := img.(*image.RGBA)
	nrgba, straight := img.(*image.NRGBA)
	var row *image.RGBA
	if !direct && !straight {
		row = image.NewRGBA(image.Rect(0, 0, w, 1))
	}
	for ty := 0; ty < th; ty++ {
		y0, y1 := ty*h/th, max(ty*h/th+1, (ty+1)*h/th)
		clear(acc)
		clear(cnt)
		for sy := y0; sy < y1 && sy < h; sy++ {
			if straight {
				// NRGBA, as PNG and lossless WebP decode to: premultiplied
				// here, which the conversion to RGBA would do more slowly
				i := nrgba.PixOffset(b.Min.X, b.Min.Y+sy)
				pix := nrgba.Pix[i : i+4*w]
				for sx := 0; sx < w; sx++ {
					tx := col[sx]
					p := pix[4*sx : 4*sx+4 : 4*sx+4]
					a := acc[4*tx : 4*tx+4 : 4*tx+4]
					if al := uint32(p[3]); al == 0xff {
						a[0] += uint32(p[0])
						a[1] += uint32(p[1])
						a[2] += uint32(p[2])
						a[3] += 0xff
					} else if al != 0 {
						a[0] += (uint32(p[0])*al + 127) / 255
						a[1] += (uint32(p[1])*al + 127) / 255
						a[2] += (uint32(p[2])*al + 127) / 255
						a[3] += al
					}
					cnt[tx]++
				}
				continue
			}
			var pix []byte
			if direct {
				i := rgba.PixOffset(b.Min.X, b.Min.Y+sy)
				pix = rgba.Pix[i : i+4*w]
			} else {
				// the standard conversions to RGBA are fast for the types
				// decoders give (NRGBA, YCbCr, Gray, ...)
				draw.Draw(row, row.Rect, img, image.Pt(b.Min.X, b.Min.Y+sy), draw.Src)
				pix = row.Pix
			}
			for sx := 0; sx < w; sx++ {
				tx := col[sx]
				p := pix[4*sx : 4*sx+4 : 4*sx+4]
				a := acc[4*tx : 4*tx+4 : 4*tx+4]
				a[0] += uint32(p[0])
				a[1] += uint32(p[1])
				a[2] += uint32(p[2])
				a[3] += uint32(p[3])
				cnt[tx]++
			}
		}
		o := out.Pix[ty*out.Stride:]
		for tx := 0; tx < tw; tx++ {
			n := cnt[tx]
			if n == 0 {
				continue
			}
			for k := 0; k < 4; k++ {
				o[4*tx+k] = uint8((acc[4*tx+k] + n/2) / n)
			}
		}
	}
	return out
}
