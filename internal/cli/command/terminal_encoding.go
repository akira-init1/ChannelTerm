package command

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

type terminalEncoding struct {
	name, description, aliases string
	codec                      encoding.Encoding
}

// Positions are stable menu numbers, independent of the window size.
// Persist canonical names only. Aliases follow the CLI v2 spelling.
var terminalEncodings = [...]terminalEncoding{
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

func findEncoding(name string) *terminalEncoding {
	name = strings.TrimSpace(name)
	for i := range terminalEncodings {
		item := &terminalEncodings[i]
		if strings.EqualFold(item.name, name) {
			return item
		}
		for _, alias := range strings.Fields(item.aliases) {
			if strings.EqualFold(alias, name) {
				return item
			}
		}
	}
	return nil
}

func encodingChoice(text string) *terminalEncoding {
	if n, err := strconv.Atoi(text); err == nil && n >= 1 && n <= len(terminalEncodings) {
		return &terminalEncodings[n-1]
	}
	return findEncoding(text)
}

// A codec belongs to one window. Only the input dispatcher encodes. The
// presentation mutex serializes decoding with codec replacement and flushing.
type terminalCodec struct {
	item                  *terminalEncoding
	decoder               *encoding.Decoder
	inputTail, outputTail []byte
}

func newTerminalCodec(item *terminalEncoding) terminalCodec {
	c := terminalCodec{item: item}
	if item.codec != nil {
		c.decoder = item.codec.NewDecoder()
	}
	return c
}

// Keep partial characters across reads, including across idle display flushes.
// The UTF-8 default preserves the original stream byte-for-byte.
func (c *terminalCodec) decode(data []byte, eof bool) ([]byte, error) {
	if c.decoder == nil {
		if c.item.name == "ASCII" {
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

// Reject the whole input batch on conversion failure. Never send a partial
// command or silently substitute '?' for an unrepresentable character.
func (c *terminalCodec) encode(data []byte) ([]byte, error) {
	if c.item.name == "UTF-8" {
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
		if c.item.name == "ASCII" && r >= utf8.RuneSelf {
			return nil, errors.New("input cannot be represented in ASCII")
		}
		end += size
	}
	result := source[:end]
	if c.item.codec != nil {
		encoded, err := c.item.codec.NewEncoder().Bytes(result)
		if err != nil {
			return nil, fmt.Errorf("input cannot be represented in %s: %w", c.item.name, err)
		}
		result = encoded
	}
	c.inputTail = bytes.Clone(source[end:])
	return result, nil
}
