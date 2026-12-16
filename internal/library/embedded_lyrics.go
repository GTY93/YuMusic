package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

// Embedded lyric extraction is implemented directly for the container formats
// we support (ID3v2 USLT/SYLT/TXXX for MP3, Vorbis comments for FLAC/OGG/OPUS,
// and the ©lyr atom for M4A/MP4). FFprobe's generic tag output is only used as
// a fallback, because it does not expose synchronized lyrics (ID3 SYLT) and
// misses embedded lyrics in several formats.

const (
	maxLyricsTagBytes = 4 << 20
	remoteLyricsPage  = 64 << 10
	remoteLyricsMax   = 8 << 20
)

type byteSource interface {
	Size() int64
	ReadAt(p []byte, off int64) (int, error)
}

type fileByteSource struct {
	f    *os.File
	size int64
}

func (s *fileByteSource) Size() int64 { return s.size }
func (s *fileByteSource) ReadAt(p []byte, off int64) (int, error) {
	return s.f.ReadAt(p, off)
}

// rangeByteSource reads a remote file through HTTP Range requests so embedded
// lyrics can be extracted from WebDAV tracks without downloading whole files.
type rangeByteSource struct {
	ctx    context.Context
	url    string
	user   string
	pass   string
	header map[string]string
	size   int64

	mu         sync.Mutex
	pages      map[int64][]byte
	inline     []byte
	inlineDone bool
}

func newRangeByteSource(ctx context.Context, rawURL, user, pass string, headers map[string]string, sizeHint int64) *rangeByteSource {
	return &rangeByteSource{
		ctx: ctx, url: rawURL, user: user, pass: pass, header: headers, size: sizeHint,
		pages: map[int64][]byte{},
	}
}

func (s *rangeByteSource) Size() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.size <= 0 {
		_ = s.loadPageLocked(0)
	}
	return s.size
}

func (s *rangeByteSource) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	if s.size > 0 && off >= s.size {
		return 0, io.EOF
	}
	if s.inlineDone {
		if off >= int64(len(s.inline)) {
			return 0, io.EOF
		}
		n := copy(p, s.inline[off:])
		if n < len(p) {
			return n, io.EOF
		}
		return n, nil
	}
	written := 0
	for written < len(p) {
		cur := off + int64(written)
		if s.size > 0 && cur >= s.size {
			if written == 0 {
				return 0, io.EOF
			}
			return written, io.EOF
		}
		idx := cur / remoteLyricsPage
		page, err := s.pageLocked(idx)
		if err != nil {
			if written > 0 {
				return written, nil
			}
			return 0, err
		}
		if s.inlineDone {
			if cur >= int64(len(s.inline)) {
				if written == 0 {
					return 0, io.EOF
				}
				return written, io.EOF
			}
			n := copy(p[written:], s.inline[cur:])
			written += n
			if written < len(p) {
				return written, io.EOF
			}
			return written, nil
		}
		if len(page) == 0 {
			if written == 0 {
				return 0, io.EOF
			}
			return written, io.EOF
		}
		inPage := int(cur - idx*remoteLyricsPage)
		if inPage >= len(page) {
			if written == 0 {
				return 0, io.EOF
			}
			return written, io.EOF
		}
		n := copy(p[written:], page[inPage:])
		written += n
		if n == 0 {
			return written, io.EOF
		}
	}
	return written, nil
}

func (s *rangeByteSource) pageLocked(idx int64) ([]byte, error) {
	if p, ok := s.pages[idx]; ok {
		return p, nil
	}
	if err := s.loadPageLocked(idx); err != nil {
		return nil, err
	}
	if p, ok := s.pages[idx]; ok {
		return p, nil
	}
	return nil, nil
}

func (s *rangeByteSource) loadPageLocked(idx int64) error {
	if idx < 0 {
		return errors.New("negative page")
	}
	if s.inlineDone {
		return nil
	}
	if _, ok := s.pages[idx]; ok {
		return nil
	}
	start := idx * remoteLyricsPage
	if s.size > 0 && start >= s.size {
		return nil
	}
	end := start + remoteLyricsPage - 1
	if s.size > 0 && end >= s.size {
		end = s.size - 1
	}
	hdr := http.Header{}
	hdr.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	for k, v := range s.header {
		hdr.Set(k, v)
	}
	resp, _, err := doUpstream(s.ctx, http.MethodGet, s.url, hdr, s.user, s.pass)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		body, err := io.ReadAll(io.LimitReader(resp.Body, remoteLyricsPage+1))
		if err != nil {
			return err
		}
		if len(body) > remoteLyricsPage {
			body = body[:remoteLyricsPage]
		}
		if total := parseContentRangeTotal(resp.Header.Get("Content-Range")); total > 0 {
			s.size = total
		}
		if len(body) == 0 {
			return nil
		}
		s.pages[idx] = body
		return nil
	case http.StatusOK:
		// Upstream ignored Range. Only keep small files in memory.
		body, err := io.ReadAll(io.LimitReader(resp.Body, remoteLyricsMax+1))
		if err != nil {
			return err
		}
		if len(body) > remoteLyricsMax {
			return errors.New("remote file too large for embedded lyric extraction")
		}
		s.inline = body
		s.inlineDone = true
		s.size = int64(len(body))
		return nil
	case http.StatusRequestedRangeNotSatisfiable:
		if total := parseContentRangeTotal(resp.Header.Get("Content-Range")); total > 0 {
			s.size = total
		}
		return nil
	default:
		return fmt.Errorf("upstream status %d", resp.StatusCode)
	}
}

func parseContentRangeTotal(v string) int64 {
	if i := strings.LastIndex(v, "/"); i >= 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(v[i+1:]), 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func readSourceAt(src byteSource, off int64, n int) []byte {
	if n <= 0 {
		return nil
	}
	buf := make([]byte, n)
	got, err := src.ReadAt(buf, off)
	if got < 0 {
		got = 0
	}
	if got > n {
		got = n
	}
	_ = err
	return buf[:got]
}

// ExtractEmbeddedLyrics extracts embedded lyrics from a local path or an HTTP
// URL. ext is the audio extension without a dot (mp3, flac, m4a, ogg, opus…).
func ExtractEmbeddedLyrics(ctx context.Context, input string, headers map[string]string, ext string, sizeHint int64) (string, error) {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		if ctx == nil {
			ctx = context.Background()
		}
		src := newRangeByteSource(ctx, input, "", "", headers, sizeHint)
		text, ok := parseEmbeddedLyrics(src, ext)
		if !ok {
			return "", nil
		}
		return text, nil
	}
	f, err := os.Open(input)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	src := &fileByteSource{f: f, size: info.Size()}
	text, ok := parseEmbeddedLyrics(src, ext)
	if !ok {
		return "", nil
	}
	return text, nil
}

func parseEmbeddedLyrics(src byteSource, ext string) (string, bool) {
	head := readSourceAt(src, 0, 16)
	if len(head) == 0 {
		return "", false
	}
	if len(head) >= 3 && string(head[:3]) == "ID3" {
		if text, ok := parseID3v2(src, 0); ok && strings.TrimSpace(text) != "" {
			return cleanLyricText(text), true
		}
	}
	if len(head) >= 4 && string(head[:4]) == "fLaC" {
		if text, ok := parseFLAC(src); ok && strings.TrimSpace(text) != "" {
			return cleanLyricText(text), true
		}
	}
	if len(head) >= 4 && string(head[:4]) == "OggS" {
		if text, ok := parseOgg(src); ok && strings.TrimSpace(text) != "" {
			return cleanLyricText(text), true
		}
	}
	if isMP4Ext(ext) || (len(head) >= 8 && string(head[4:8]) == "ftyp") {
		if text, ok := parseMP4(src); ok && strings.TrimSpace(text) != "" {
			return cleanLyricText(text), true
		}
	}
	if ext == "mp3" || ext == "ape" || ext == "wav" {
		if text, ok := parseAPEv2(src); ok && strings.TrimSpace(text) != "" {
			return cleanLyricText(text), true
		}
	}
	return "", false
}

func isMP4Ext(ext string) bool {
	switch ext {
	case "m4a", "mp4", "m4b", "alac", "mov", "aac":
		return true
	}
	return false
}

func cleanLyricText(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimRight(s, "\x00")
	return strings.TrimSpace(s)
}

/* ================= ID3v2 ================= */

func syncsafe(b []byte) int {
	if len(b) < 4 {
		return 0
	}
	return int(b[0]&0x7f)<<21 | int(b[1]&0x7f)<<14 | int(b[2]&0x7f)<<7 | int(b[3]&0x7f)
}

func deUnsync(b []byte) []byte {
	if !bytes.Contains(b, []byte{0xff, 0x00}) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xff && i+1 < len(b) && b[i+1] == 0x00 {
			i++
		}
	}
	return out
}

func validFrameID(id []byte) bool {
	if len(id) == 0 {
		return false
	}
	for _, c := range id {
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func parseID3v2(src byteSource, base int64) (string, bool) {
	h := readSourceAt(src, base, 10)
	if len(h) < 10 || string(h[:3]) != "ID3" {
		return "", false
	}
	major := h[3]
	flags := h[5]
	tagSize := syncsafe(h[6:10])
	if tagSize <= 0 {
		return "", false
	}
	if tagSize > maxLyricsTagBytes {
		tagSize = maxLyricsTagBytes
	}
	body := readSourceAt(src, base+10, tagSize)
	if len(body) == 0 {
		return "", false
	}
	if flags&0x80 != 0 {
		body = deUnsync(body)
	}
	off := 0
	if flags&0x40 != 0 && major >= 3 {
		if len(body) >= 4 {
			if major == 3 {
				extSize := int(binary.BigEndian.Uint32(body[:4]))
				off = 4 + extSize
			} else {
				extSize := syncsafe(body[:4])
				if extSize < 6 {
					extSize = 6
				}
				off = extSize
			}
		}
		if off < 0 || off > len(body) {
			return "", false
		}
	}
	var synced, plain, txxxSynced, txxxPlain string
	for off < len(body) {
		if len(body)-off < 6 {
			break
		}
		if body[off] == 0 {
			break // padding
		}
		var id string
		var fsize int
		var headerLen int
		var formatFlags byte
		if major == 2 {
			if !validFrameID(body[off : off+3]) {
				break
			}
			id = string(body[off : off+3])
			fsize = int(body[off+3])<<16 | int(body[off+4])<<8 | int(body[off+5])
			headerLen = 6
		} else {
			if !validFrameID(body[off : off+4]) {
				break
			}
			id = string(body[off : off+4])
			if major == 4 {
				fsize = syncsafe(body[off+4 : off+8])
				formatFlags = body[off+9]
			} else {
				fsize = int(binary.BigEndian.Uint32(body[off+4 : off+8]))
				formatFlags = body[off+9]
			}
			headerLen = 10
		}
		if fsize < 0 || fsize > len(body)-off-headerLen {
			break
		}
		data := body[off+headerLen : off+headerLen+fsize]
		off += headerLen + fsize
		if major == 4 {
			if formatFlags&0x04 != 0 || formatFlags&0x08 != 0 {
				continue // encrypted / compressed
			}
			if formatFlags&0x02 != 0 {
				data = deUnsync(data)
			}
			if formatFlags&0x01 != 0 && len(data) >= 4 {
				data = data[4:]
			}
		} else if major == 3 {
			if formatFlags&0x40 != 0 || formatFlags&0x80 != 0 {
				continue // encrypted / compressed
			}
		}
		switch id {
		case "USLT", "ULT":
			if plain == "" {
				plain = parseID3USLT(data)
			}
		case "SYLT", "SLT":
			if synced == "" {
				synced = parseID3SYLT(data)
			}
		case "TXXX", "TXX":
			_, v, isSynced := parseID3TXXX(data)
			if v == "" {
				continue
			}
			if isSynced {
				if txxxSynced == "" {
					txxxSynced = v
				}
			} else if txxxPlain == "" {
				txxxPlain = v
			}
		}
	}
	if strings.TrimSpace(synced) != "" {
		return synced, true
	}
	if strings.TrimSpace(txxxSynced) != "" {
		return txxxSynced, true
	}
	if strings.TrimSpace(plain) != "" {
		return plain, true
	}
	if strings.TrimSpace(txxxPlain) != "" {
		return txxxPlain, true
	}
	return "", false
}

func splitTerminated(enc byte, b []byte) (head, rest []byte) {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(b); i += 2 {
			if b[i] == 0 && b[i+1] == 0 {
				return b[:i], b[i+2:]
			}
		}
		return b, nil
	}
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i], b[i+1:]
	}
	return b, nil
}

func decodeID3Text(enc byte, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	switch enc {
	case 0:
		rs := make([]rune, 0, len(b))
		for _, c := range b {
			rs = append(rs, rune(c))
		}
		return string(rs)
	case 1:
		big := false
		if len(b) >= 2 {
			if b[0] == 0xfe && b[1] == 0xff {
				big = true
				b = b[2:]
			} else if b[0] == 0xff && b[1] == 0xfe {
				b = b[2:]
			}
		}
		if len(b)%2 == 1 {
			b = b[:len(b)-1]
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			if big {
				u = append(u, binary.BigEndian.Uint16(b[i:i+2]))
			} else {
				u = append(u, binary.LittleEndian.Uint16(b[i:i+2]))
			}
		}
		return string(utf16.Decode(u))
	case 2:
		if len(b)%2 == 1 {
			b = b[:len(b)-1]
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, binary.BigEndian.Uint16(b[i:i+2]))
		}
		return string(utf16.Decode(u))
	case 3:
		return strings.ToValidUTF8(string(b), "")
	default:
		return strings.ToValidUTF8(string(b), "")
	}
}

func parseID3USLT(data []byte) string {
	if len(data) < 4 {
		return ""
	}
	enc := data[0]
	_, rest := splitTerminated(enc, data[4:])
	text := decodeID3Text(enc, rest)
	return cleanLyricText(text)
}

func parseID3TXXX(data []byte) (desc, value string, synced bool) {
	if len(data) < 2 {
		return "", "", false
	}
	enc := data[0]
	head, rest := splitTerminated(enc, data[1:])
	desc = strings.ToLower(strings.TrimSpace(decodeID3Text(enc, head)))
	value = cleanLyricText(decodeID3Text(enc, rest))
	switch desc {
	case "lyrics", "unsyncedlyrics", "unsynced lyrics", "unsynced_lyrics", "uslt":
		return desc, value, false
	case "syncedlyrics", "synced lyrics", "synced_lyrics", "lrc", "sylt":
		return desc, value, true
	}
	return desc, "", false
}

func parseID3SYLT(data []byte) string {
	if len(data) < 6 {
		return ""
	}
	enc := data[0]
	tsFormat := data[4]
	_, rest := splitTerminated(enc, data[6:])
	lines := make([]string, 0, 16)
	for len(rest) > 0 {
		head, after := splitTerminated(enc, rest)
		if len(after) < 4 {
			break
		}
		ts := binary.BigEndian.Uint32(after[:4])
		rest = after[4:]
		text := cleanLyricText(decodeID3Text(enc, head))
		if text == "" {
			continue
		}
		var ms int64
		if tsFormat == 2 {
			ms = int64(ts)
		} else {
			// MPEG frame count: approximate 26.12 ms per frame at 44.1 kHz.
			ms = int64(float64(ts) * 1152.0 / 44100.0 * 1000.0)
		}
		min := ms / 60000
		sec := float64(ms%60000) / 1000.0
		lines = append(lines, fmt.Sprintf("[%02d:%05.2f]%s", min, sec, text))
	}
	return strings.Join(lines, "\n")
}

/* ================= Vorbis comments (FLAC / OGG / OPUS) ================= */

func parseVorbisComments(data []byte) (string, bool) {
	if len(data) < 8 {
		return "", false
	}
	vendorLen := int(binary.LittleEndian.Uint32(data[:4]))
	pos := 4 + vendorLen
	if pos < 0 || pos+4 > len(data) {
		return "", false
	}
	count := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
	pos += 4
	var synced, plain string
	for i := 0; i < count && pos+4 <= len(data); i++ {
		l := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if l < 0 || l > len(data)-pos {
			break
		}
		kv := string(data[pos : pos+l])
		pos += l
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		val = cleanLyricText(val)
		if val == "" {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(key)) {
		case "SYNCEDLYRICS", "SYLT", "LRC":
			if synced == "" {
				synced = val
			}
		case "LYRICS", "UNSYNCEDLYRICS", "UNSYNCED LYRICS", "UNSYNCED_LYRICS":
			if plain == "" {
				plain = val
			}
		}
	}
	if synced != "" {
		return synced, true
	}
	if plain != "" {
		return plain, true
	}
	return "", false
}

func parseFLAC(src byteSource) (string, bool) {
	off := int64(4)
	for i := 0; i < 64; i++ {
		hdr := readSourceAt(src, off, 4)
		if len(hdr) < 4 {
			break
		}
		last := hdr[0]&0x80 != 0
		typ := hdr[0] & 0x7f
		length := int64(hdr[1])<<16 | int64(hdr[2])<<8 | int64(hdr[3])
		if typ == 4 {
			if length > maxLyricsTagBytes {
				length = maxLyricsTagBytes
			}
			data := readSourceAt(src, off+4, int(length))
			return parseVorbisComments(data)
		}
		if last {
			break
		}
		off += 4 + length
	}
	return "", false
}

func parseOgg(src byteSource) (string, bool) {
	total := src.Size()
	if total <= 0 {
		return "", false
	}
	const maxScan = 2 << 20
	if total > maxScan {
		total = maxScan
	}
	off := int64(0)
	var cur []byte
	var packets [][]byte
	for off+27 <= total {
		hdr := readSourceAt(src, off, 27)
		if len(hdr) < 27 || string(hdr[:4]) != "OggS" {
			break
		}
		nseg := int(hdr[26])
		if nseg == 0 || off+27+int64(nseg) > total {
			break
		}
		segTable := readSourceAt(src, off+27, nseg)
		dataOff := off + 27 + int64(nseg)
		payloadLen := 0
		for _, seg := range segTable {
			payloadLen += int(seg)
		}
		if int64(payloadLen) > total-dataOff {
			break
		}
		payload := readSourceAt(src, dataOff, payloadLen)
		p := 0
		for _, seg := range segTable {
			n := int(seg)
			if p+n > len(payload) {
				break
			}
			cur = append(cur, payload[p:p+n]...)
			p += n
			if n < 255 {
				packets = append(packets, cur)
				cur = nil
			}
		}
		// Check completed packets for Vorbis comment header / OpusTags.
		for _, pkt := range packets {
			if len(pkt) >= 8 && pkt[0] == 3 && string(pkt[1:7]) == "vorbis" {
				return parseVorbisComments(pkt[7:])
			}
			if len(pkt) >= 8 && string(pkt[:8]) == "OpusTags" {
				return parseVorbisComments(pkt[8:])
			}
		}
		if len(packets) > 8 {
			packets = packets[:8]
		}
		off = dataOff + int64(payloadLen)
	}
	return "", false
}

/* ================= MP4 / M4A ================= */

func parseMP4(src byteSource) (string, bool) {
	size := src.Size()
	if size <= 0 {
		return "", false
	}
	return findMP4Lyrics(src, 0, size, 0)
}

func isPrintableAtomType(b []byte) bool {
	if len(b) != 4 {
		return false
	}
	for _, c := range b {
		if c == 0xa9 {
			continue
		}
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func findMP4Lyrics(src byteSource, start, end int64, depth int) (string, bool) {
	if depth > 8 {
		return "", false
	}
	off := start
	for off+8 <= end {
		hdr := readSourceAt(src, off, 8)
		if len(hdr) < 8 {
			break
		}
		sz := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		headerSize := int64(8)
		if sz == 1 {
			if off+16 > end {
				break
			}
			ext := readSourceAt(src, off+8, 8)
			if len(ext) < 8 {
				break
			}
			sz = int64(binary.BigEndian.Uint64(ext))
			headerSize = 16
		} else if sz == 0 {
			sz = end - off
		}
		if sz < headerSize || off+sz > end {
			break
		}
		payloadStart := off + headerSize
		payloadEnd := off + sz
		switch typ {
		case "moov", "udta", "ilst":
			if text, ok := findMP4Lyrics(src, payloadStart, payloadEnd, depth+1); ok {
				return text, true
			}
		case "meta":
			childStart := payloadStart
			if payloadEnd-payloadStart >= 8 {
				peek := readSourceAt(src, payloadStart, 8)
				if len(peek) == 8 && !isPrintableAtomType(peek[4:8]) {
					childStart += 4
				}
			}
			if text, ok := findMP4Lyrics(src, childStart, payloadEnd, depth+1); ok {
				return text, true
			}
		case "\xa9lyr", "©lyr":
			if text, ok := findMP4DataText(src, payloadStart, payloadEnd); ok {
				return text, true
			}
		}
		off += sz
	}
	return "", false
}

func findMP4DataText(src byteSource, start, end int64) (string, bool) {
	off := start
	for off+8 <= end {
		hdr := readSourceAt(src, off, 8)
		if len(hdr) < 8 {
			break
		}
		sz := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		headerSize := int64(8)
		if sz == 1 {
			if off+16 > end {
				break
			}
			ext := readSourceAt(src, off+8, 8)
			if len(ext) < 8 {
				break
			}
			sz = int64(binary.BigEndian.Uint64(ext))
			headerSize = 16
		} else if sz == 0 {
			sz = end - off
		}
		if sz < headerSize || off+sz > end {
			break
		}
		if typ == "data" {
			dataStart := off + headerSize + 8 // 4-byte type indicator + 4-byte locale
			if dataStart < off+sz {
				n := off + sz - dataStart
				if n > maxLyricsTagBytes {
					n = maxLyricsTagBytes
				}
				b := readSourceAt(src, dataStart, int(n))
				text := cleanLyricText(string(b))
				if text != "" {
					return text, true
				}
			}
		}
		off += sz
	}
	return "", false
}

/* ================= APEv2 (trailing tag, e.g. MP3) ================= */

func parseAPEv2(src byteSource) (string, bool) {
	size := src.Size()
	if size < 32 {
		return "", false
	}
	footer := readSourceAt(src, size-32, 32)
	if len(footer) < 32 || string(footer[:8]) != "APETAGEX" {
		return "", false
	}
	tagSize := int64(binary.LittleEndian.Uint32(footer[12:16]))
	if tagSize < 32 || tagSize > maxLyricsTagBytes || tagSize > size {
		return "", false
	}
	start := size - tagSize
	// Skip footer (last 32 bytes); items are before it.
	data := readSourceAt(src, start, int(tagSize-32))
	pos := 0
	for pos+8 <= len(data) {
		valSize := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
		flags := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		pos += 8
		if valSize < 0 || valSize > len(data)-pos {
			break
		}
		keyEnd := bytes.IndexByte(data[pos:], 0)
		if keyEnd < 0 {
			break
		}
		key := strings.ToLower(string(data[pos : pos+keyEnd]))
		pos += keyEnd + 1
		if valSize > len(data)-pos {
			break
		}
		val := data[pos : pos+valSize]
		pos += valSize
		// flags bit 1 means binary value; lyrics should be text.
		if flags&2 != 0 {
			continue
		}
		if key == "lyrics" || key == "unsyncedlyrics" || key == "syncedlyrics" || key == "lrc" {
			text := cleanLyricText(string(val))
			if text != "" {
				return text, true
			}
		}
	}
	return "", false
}

// embeddedLyricInput builds the local path or remote URL plus headers for a
// track so embedded lyrics can be re-extracted on demand.
func (s *Service) embeddedLyricInput(track TrackRow) (string, map[string]string, string, error) {
	src, err := s.GetSource(track.SourceID)
	if err != nil {
		return "", nil, "", errors.New("曲源不存在")
	}
	ext := strings.ToLower(strings.TrimPrefix(track.Ext, "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(track.Path), "."))
	}
	if src.Type == "local" {
		p, err := safeJoin(src.RootPath, track.Path)
		if err != nil {
			return "", nil, "", errors.New("曲目路径不合法")
		}
		return p, nil, ext, nil
	}
	pw, err := s.SourcePassword(src)
	if err != nil {
		return "", nil, "", errors.New("曲源凭据无法解密")
	}
	return joinURL(src.URL, src.RemotePath, track.Path), basicHeaders(src.Username, pw), ext, nil
}

// ExtractTrackEmbeddedLyrics re-reads embedded lyrics for one track, updates
// the database and invalidates the in-memory lyric cache. Manual lyrics and
// sidecar .lrc files keep their higher priority when resolving.
func (s *Service) ExtractTrackEmbeddedLyrics(ctx context.Context, track TrackRow) (string, error) {
	input, headers, ext, err := s.embeddedLyricInput(track)
	if err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ectx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	text, err := ExtractEmbeddedLyrics(ectx, input, headers, ext, track.Size)
	if err != nil {
		return "", err
	}
	if _, err := s.db.Exec(`UPDATE tracks SET lyrics_embedded = ?, updated_at = ? WHERE id = ?`, text, nowMs(), track.ID); err != nil {
		return "", err
	}
	s.invalidateLyrics(track.ID)
	return text, nil
}

// ExtractLyricsForTracks re-extracts embedded lyrics for a list of tracks or
// all tracks of a source (or the whole library when both are empty). It uses a
// small worker pool to avoid hammering WebDAV servers.
func (s *Service) ExtractLyricsForTracks(ctx context.Context, trackIDs []int64, sourceID int64) (total, updated, failed int, err error) {
	q := `SELECT ` + trackCols + ` FROM tracks t JOIN sources s ON s.id = t.source_id WHERE 1=1`
	args := []any{}
	if len(trackIDs) > 0 {
		q += ` AND t.id IN (` + placeholders(len(trackIDs)) + `)`
		for _, id := range trackIDs {
			args = append(args, id)
		}
	} else if sourceID > 0 {
		q += ` AND t.source_id = ?`
		args = append(args, sourceID)
	}
	q += ` ORDER BY t.id`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return 0, 0, 0, err
	}
	list := []TrackRow{}
	for rows.Next() {
		t, scanErr := scanTrack(rows)
		if scanErr != nil {
			rows.Close()
			return 0, 0, 0, scanErr
		}
		list = append(list, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, 0, err
	}
	total = len(list)
	if total == 0 {
		return 0, 0, 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	type result struct {
		ok bool
	}
	workers := 4
	if total < workers {
		workers = total
	}
	jobs := make(chan TrackRow)
	results := make(chan result, total)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for tr := range jobs {
				if _, e := s.ExtractTrackEmbeddedLyrics(ctx, tr); e != nil {
					results <- result{ok: false}
				} else {
					results <- result{ok: true}
				}
			}
		}()
	}
	go func() {
		for _, tr := range list {
			jobs <- tr
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	for r := range results {
		if r.ok {
			updated++
		} else {
			failed++
		}
	}
	return total, updated, failed, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
	}
	return b.String()
}
