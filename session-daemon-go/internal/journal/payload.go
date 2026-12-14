package journal

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"sync"
)

var marshalPayloadOpts = jsonv2.JoinOptions(
	jsonv2.Deterministic(false),
	jsontext.EscapeForHTML(false),
	jsontext.EscapeForJS(false),
	jsonv2.FormatNilSliceAsNull(true),
	jsonv2.FormatNilMapAsNull(true),
)

type pooledPayloadDecoder struct {
	reader bytes.Reader
	dec    *jsontext.Decoder
}

var payloadDecoderPool = sync.Pool{
	New: func() any {
		p := &pooledPayloadDecoder{}
		p.dec = jsontext.NewDecoder(&p.reader)
		return p
	},
}

func encodePayload(payload map[string]any) ([]byte, error) {
	return jsonv2.Marshal(payload, marshalPayloadOpts)
}

// DecodePayload preserves opaque native numeric identifiers through persistence
// using Go 1.27 encoding/json/jsontext with pooled decoders.
func DecodePayload(raw []byte, payload *map[string]any) error {
	p := payloadDecoderPool.Get().(*pooledPayloadDecoder)
	p.reader.Reset(raw)
	p.dec.Reset(&p.reader)
	defer func() {
		p.reader.Reset(nil)
		payloadDecoderPool.Put(p)
	}()

	tok, err := p.dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		*payload = nil
		return nil
	case '{':
		obj, err := decodePayloadObject(p.dec)
		if err != nil {
			return err
		}
		*payload = obj
		return nil
	default:
		return fmt.Errorf("expected JSON object or null for payload, got %v", tok.Kind())
	}
}

func decodePayloadValue(dec *jsontext.Decoder) (any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case 'n':
		return nil, nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	case '"':
		return tok.String(), nil
	case '0':
		return json.Number(tok.String()), nil
	case '{':
		return decodePayloadObject(dec)
	case '[':
		return decodePayloadArray(dec)
	default:
		return nil, fmt.Errorf("unexpected JSON token kind %v", tok.Kind())
	}
}

func decodePayloadObject(dec *jsontext.Decoder) (map[string]any, error) {
	obj := make(map[string]any)
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		key := keyTok.String()
		val, err := decodePayloadValue(dec)
		if err != nil {
			return nil, err
		}
		obj[key] = val
	}
	if _, err := dec.ReadToken(); err != nil && err != io.EOF {
		return nil, err
	}
	return obj, nil
}

func decodePayloadArray(dec *jsontext.Decoder) ([]any, error) {
	arr := make([]any, 0)
	for dec.PeekKind() != ']' {
		val, err := decodePayloadValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, val)
	}
	if _, err := dec.ReadToken(); err != nil && err != io.EOF {
		return nil, err
	}
	return arr, nil
}
