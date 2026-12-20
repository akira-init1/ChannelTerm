package presentation

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// Encoding describes a supported terminal character encoding.
type Encoding struct {
	Name, Description, Aliases string
	codec                      encoding.Encoding
}

// Encodings returns a private copy of the supported encodings in stable order.
// The first entry preserves the original UTF-8 stream byte for byte.
func Encodings() []Encoding {
	return []Encoding{
		{"UTF-8", "Unicode", "utf8", nil},
		{"ASCII", "US-ASCII", "us-ascii", nil},
		{"ISO-8859-1", "Western European", "latin1", charmap.ISO8859_1},
		{"Windows-1252", "Western European", "cp1252", charmap.Windows1252},
		{"GBK", "Simplified Chinese", "cp936 windows-936", simplifiedchinese.GBK},
		{"GB18030", "Chinese", "", simplifiedchinese.GB18030},
		{"Big5", "Traditional Chinese", "cp950", traditionalchinese.Big5},
		{"Shift_JIS", "Japanese", "shift-jis sjis cp932", japanese.ShiftJIS},
		{"EUC-KR", "Korean", "euckr cp949", korean.EUCKR},
		{"Windows-1251", "Cyrillic", "cp1251", charmap.Windows1251},
		{"CP437", "IBM PC / DOS", "ibm437", charmap.CodePage437},
		{"CP850", "Western European / DOS", "ibm850", charmap.CodePage850},

		{"ISO-8859-2", "Central European", "latin2", charmap.ISO8859_2},
		{"ISO-8859-3", "South European", "", charmap.ISO8859_3},
		{"ISO-8859-4", "North European", "", charmap.ISO8859_4},
		{"ISO-8859-5", "Cyrillic", "", charmap.ISO8859_5},
		{"ISO-8859-6", "Arabic", "", charmap.ISO8859_6},
		{"ISO-8859-7", "Greek", "", charmap.ISO8859_7},
		{"ISO-8859-8", "Hebrew", "", charmap.ISO8859_8},
		{"ISO-8859-9", "Turkish", "", charmap.ISO8859_9},
		{"ISO-8859-10", "Nordic", "", charmap.ISO8859_10},
		{"ISO-8859-13", "Baltic", "", charmap.ISO8859_13},
		{"ISO-8859-14", "Celtic", "", charmap.ISO8859_14},
		{"ISO-8859-15", "Western European", "", charmap.ISO8859_15},
		{"ISO-8859-16", "South-Eastern European", "", charmap.ISO8859_16},

		{"Windows-874", "Thai", "cp874", charmap.Windows874},
		{"Windows-1250", "Central European", "cp1250", charmap.Windows1250},
		{"Windows-1253", "Greek", "cp1253", charmap.Windows1253},
		{"Windows-1254", "Turkish", "cp1254", charmap.Windows1254},
		{"Windows-1255", "Hebrew", "cp1255", charmap.Windows1255},
		{"Windows-1256", "Arabic", "cp1256", charmap.Windows1256},
		{"Windows-1257", "Baltic", "cp1257", charmap.Windows1257},
		{"Windows-1258", "Vietnamese", "cp1258", charmap.Windows1258},
		{"EUC-JP", "Japanese", "eucjp", japanese.EUCJP},
		{"KOI8-R", "Russian", "koi8r", charmap.KOI8R},
		{"KOI8-U", "Ukrainian", "koi8u", charmap.KOI8U},
		{"CP866", "Russian / DOS", "ibm866", charmap.CodePage866},
	}
}

// Codec retains partial input and output characters for one attachment.
// Its zero value passes bytes through. Serialize each direction independently
// and finish decoding before replacing the codec.
type Codec struct {
	item                  *Encoding
	decoder               *encoding.Decoder
	inputTail, outputTail []byte
}

// NewCodec prepares independent input and output state for one attachment.
func NewCodec(item *Encoding) Codec {
	c := Codec{item: item}
	if item != nil && item.codec != nil {
		c.decoder = item.codec.NewDecoder()
	}
	return c
}

// Decode keeps partial characters across reads, including across idle display flushes.
// The UTF-8 default preserves the original stream byte-for-byte.
func (c *Codec) Decode(data []byte, eof bool) ([]byte, error) {
	if c.item == nil {
		return data, nil
	}
	if c.decoder == nil {
		if c.item.Name == "ASCII" {
			return bytes.Map(func(r rune) rune {
				if r >= utf8.RuneSelf {
					return utf8.RuneError
				}
				return r
			}, data), nil
		}
		return data, nil
	}
	src := append(c.outputTail, data...)
	dst := make([]byte, len(src)*3+4)
	n, used, err := c.decoder.Transform(dst, src, eof)
	c.outputTail = append(c.outputTail[:0], src[used:]...)
	if errors.Is(err, transform.ErrShortSrc) && !eof {
		err = nil
	}
	return dst[:n], err
}

// Encode rejects the whole input batch on conversion failure. Never send a partial
// command or silently substitute '?' for an unrepresentable character.
func (c *Codec) Encode(data []byte) ([]byte, error) {
	if c.item == nil || c.item.Name == "UTF-8" {
		return data, nil
	}
	source := append(c.inputTail, data...)
	c.inputTail = nil
	end := 0
	for end < len(source) && utf8.FullRune(source[end:]) {
		r, size := utf8.DecodeRune(source[end:])
		if r == utf8.RuneError && size == 1 {
			return nil, errors.New("invalid UTF-8 input")
		}
		if c.item.Name == "ASCII" && r >= utf8.RuneSelf {
			return nil, errors.New("input cannot be represented in ASCII")
		}
		end += size
	}
	result := source[:end]
	if c.item.codec != nil {
		encoded, err := c.item.codec.NewEncoder().Bytes(result)
		if err != nil {
			return nil, fmt.Errorf("input cannot be represented in %s: %w", c.item.Name, err)
		}
		result = encoded
	}
	c.inputTail = bytes.Clone(source[end:])
	return result, nil
}

// Name returns the configured encoding, or UTF-8 for the pass-through codec.
func (c *Codec) Name() string {
	if c.item == nil {
		return "UTF-8"
	}
	return c.item.Name
}
