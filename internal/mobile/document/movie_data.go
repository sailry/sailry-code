package document

import (
	"bytes"
	"encoding/binary"
)

// Check the container, not just a name or a remote Content-Type. The system
// video decoder is still responsible for tracks and codec support.
func validMovie(data []byte, mime string) bool {
	if len(data) < 16 || int64(len(data)) > Movie.Limit() {
		return false
	}
	switch mime {
	case "video/webm":
		// EBML header, DocType webm, then Segment. Matroska shares the magic.
		if !bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")) {
			return false
		}
		header, segment, ok := movieEBMLHeader(data[4:])
		return ok && bytes.Contains(header, []byte("\x42\x82\x84webm")) && bytes.HasPrefix(segment, []byte("\x18\x53\x80\x67"))
	case "video/mp4", "video/quicktime":
		return movieBoxes(data, mime)
	}
	return false
}

func movieEBMLHeader(data []byte) ([]byte, []byte, bool) {
	// The first set bit determines the byte length of an EBML size.
	for n := 1; n <= 8 && n <= len(data); n++ {
		mask := byte(0x80 >> (n - 1))
		if data[0]&mask == 0 {
			continue
		}
		size := uint64(data[0] & (mask - 1))
		for _, b := range data[1:n] {
			size = size<<8 | uint64(b)
		}
		data = data[n:]
		if size > uint64(len(data)) {
			break
		}
		return data[:size], data[size:], true
	}
	return nil, nil, false
}

func movieBoxes(data []byte, mime string) bool {
	if len(data) < 8 {
		return false
	}
	switch string(data[4:8]) {
	case "ftyp", "moov", "mdat", "free", "skip", "wide":
	default:
		return false
	}
	var moov, mdat, brand bool
	for len(data) > 0 {
		if len(data) < 8 {
			return false
		}
		size := uint64(binary.BigEndian.Uint32(data))
		header := uint64(8)
		switch size {
		case 0:
			size = uint64(len(data))
		case 1:
			if len(data) < 16 {
				return false
			}
			size = binary.BigEndian.Uint64(data[8:])
			header = 16
		}
		if size < header || size > uint64(len(data)) {
			return false
		}
		body := data[header:size]
		switch string(data[4:8]) {
		case "ftyp":
			if len(body) < 8 || brand {
				return false
			}
			switch string(body[:4]) {
			case "qt  ":
				brand = mime == "video/quicktime"
			case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "mp41", "mp42", "avc1", "M4V ", "dash":
				brand = mime == "video/mp4"
			}
			if !brand {
				return false
			}
		case "moov":
			if !movieLocalReferences(body) {
				return false
			}
			moov = len(body) >= 8
		case "mdat":
			mdat = mdat || len(body) > 0
		}
		data = data[size:]
	}
	// Older QuickTime files can omit ftyp.
	return moov && mdat && (brand || mime == "video/quicktime")
}

// Reject reference movies and external data references before the system
// media engine sees them. A self-contained data entry sets flag bit zero.
func movieLocalReferences(body []byte) bool {
	if bytes.Contains(body, []byte("rmra")) {
		return false
	}
	for {
		i := bytes.Index(body, []byte("dref"))
		if i < 0 {
			return true
		}
		if len(body)-i < 12 {
			return false
		}
		count := binary.BigEndian.Uint32(body[i+8:])
		body = body[i+12:]
		for range count {
			if len(body) < 12 || body[11]&1 == 0 {
				return false
			}
			size := binary.BigEndian.Uint32(body)
			if size < 12 || uint64(size) > uint64(len(body)) {
				return false
			}
			body = body[size:]
		}
	}
}
