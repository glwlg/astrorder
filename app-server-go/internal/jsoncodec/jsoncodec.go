// Package jsoncodec wraps Go 1.27's standard-library encoding/json/v2 and
// encoding/json/jsontext engines with API-wire-compatible options (preserving
// null for nil slices/maps and duplicate-key/case-insensitive tolerances where
// callers rely on v1 semantics) while disabling expensive v1 HTML/JS escaping
// and unnecessary map-key sorting on hot API paths.
package jsoncodec

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"sync"
)

type pooledDecoder struct {
	reader bytes.Reader
	dec    *jsontext.Decoder
}

var decoderPool = sync.Pool{
	New: func() any {
		p := &pooledDecoder{}
		p.dec = jsontext.NewDecoder(&p.reader, jsontextReadOpts)
		return p
	},
}

func borrowDecoder(data []byte) *pooledDecoder {
	p := decoderPool.Get().(*pooledDecoder)
	p.reader.Reset(data)
	p.dec.Reset(&p.reader, jsontextReadOpts)
	return p
}

func releaseDecoder(p *pooledDecoder) {
	p.reader.Reset(nil)
	decoderPool.Put(p)
}

var (
	// marshalFastOpts disables HTML/JS character escaping and map-key sorting
	// while keeping v1 nil-slice/nil-map null semantics for API compatibility.
	marshalFastOpts = jsonv2.JoinOptions(
		jsonv2.FormatNilSliceAsNull(true),
		jsonv2.FormatNilMapAsNull(true),
		jsontext.EscapeForHTML(false),
		jsontext.EscapeForJS(false),
		jsonv2.Deterministic(false),
	)

	// marshalDeterministicOpts keeps deterministic map-key ordering for
	// content-hashed / ETag responses while skipping expensive HTML/JS escaping.
	marshalDeterministicOpts = jsonv2.JoinOptions(
		jsonv2.FormatNilSliceAsNull(true),
		jsonv2.FormatNilMapAsNull(true),
		jsontext.EscapeForHTML(false),
		jsontext.EscapeForJS(false),
		jsonv2.Deterministic(true),
	)

	// unmarshalOpts matches v1 tolerances for external/native JSON payloads.
	unmarshalOpts = jsonv2.JoinOptions(
		jsonv2.MatchCaseInsensitiveNames(true),
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)

	jsontextReadOpts = jsonv2.JoinOptions(
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
)

// Marshal encodes v using encoding/json/v2 without HTML/JS escaping or map sorting.
func Marshal(v any) ([]byte, error) {
	return jsonv2.Marshal(v, marshalFastOpts)
}

// MarshalDeterministic encodes v using encoding/json/v2 with deterministic map
// key ordering (for ETag / content-hash stability) and without HTML/JS escaping.
func MarshalDeterministic(v any) ([]byte, error) {
	return jsonv2.Marshal(v, marshalDeterministicOpts)
}

// MarshalWrite streams v directly to w using encoding/json/v2, avoiding
// intermediate []byte allocations on hot HTTP responses.
func MarshalWrite(w io.Writer, v any) error {
	return jsonv2.MarshalWrite(w, v, marshalFastOpts)
}

// Unmarshal decodes data into v using encoding/json/v2.
func Unmarshal(data []byte, v any) error {
	return jsonv2.Unmarshal(data, v, unmarshalOpts)
}

// UnmarshalRead decodes a single JSON value from r into v using encoding/json/v2.
func UnmarshalRead(r io.Reader, v any) error {
	return jsonv2.UnmarshalRead(r, v, unmarshalOpts)
}

// UnmarshalUseNumber decodes data while preserving JSON numbers as json.Number
// (preventing 64-bit integer precision loss when decoding into map[string]any / any).
// For *map[string]any and *any targets, it decodes directly from jsontext.Decoder
// with zero reflection overhead.
func UnmarshalUseNumber(data []byte, v any) error {
	switch dst := v.(type) {
	case *map[string]any:
		if dst == nil {
			return errors.New("jsoncodec: nil *map[string]any destination")
		}
		p := borrowDecoder(data)
		defer releaseDecoder(p)
		dec := p.dec
		if dec.PeekKind() == 'n' {
			if _, err := dec.ReadToken(); err != nil {
				return err
			}
			*dst = nil
			return ensureEOF(dec)
		}
		m, err := decodeObjectUseNumber(dec)
		if err != nil {
			return err
		}
		if err := ensureEOF(dec); err != nil {
			return err
		}
		*dst = m
		return nil
	case *any:
		if dst == nil {
			return errors.New("jsoncodec: nil *any destination")
		}
		p := borrowDecoder(data)
		defer releaseDecoder(p)
		dec := p.dec
		val, err := decodeValueUseNumber(dec)
		if err != nil {
			return err
		}
		if err := ensureEOF(dec); err != nil {
			return err
		}
		*dst = val
		return nil
	default:
		dec := jsonv1.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		return dec.Decode(v)
	}
}

func ensureEOF(dec *jsontext.Decoder) error {
	_, err := dec.ReadToken()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("jsoncodec: unexpected trailing data after JSON value")
}

func decodeValueUseNumber(dec *jsontext.Decoder) (any, error) {
	switch dec.PeekKind() {
	case '{':
		return decodeObjectUseNumber(dec)
	case '[':
		return decodeArrayUseNumber(dec)
	case '0':
		raw, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		return jsonv1.Number(raw), nil
	default:
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		switch tok.Kind() {
		case '"':
			return tok.String(), nil
		case 't', 'f':
			return tok.Bool(), nil
		case 'n':
			return nil, nil
		default:
			return nil, errors.New("jsoncodec: unexpected JSON token")
		}
	}
}

func decodeObjectUseNumber(dec *jsontext.Decoder) (map[string]any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	if tok.Kind() != '{' {
		return nil, errors.New("jsoncodec: expected JSON object")
	}
	out := make(map[string]any, 8)
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		key := keyTok.String()
		val, err := decodeValueUseNumber(dec)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeArrayUseNumber(dec *jsontext.Decoder) ([]any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	if tok.Kind() != '[' {
		return nil, errors.New("jsoncodec: expected JSON array")
	}
	out := make([]any, 0, 4)
	for dec.PeekKind() != ']' {
		val, err := decodeValueUseNumber(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	return out, nil
}
