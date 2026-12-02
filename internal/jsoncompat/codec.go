// Package jsoncompat preserves the log evidence and configuration JSON contracts
// with native codecs. Its interface numbers retain the standard Number identity.
package jsoncompat

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
)

type Number = jsonv1.Number

func Marshal(value any) ([]byte, error) { return jsonv2.Marshal(value, jsonv1.DefaultOptionsV1()) }
func Unmarshal(raw []byte, value any) error {
	return jsonv2.Unmarshal(raw, value, jsonv1.DefaultOptionsV1())
}

var rawNumbers = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(unmarshalNumber))

func unmarshalNumber(d *jsontext.Decoder, value *any) error {
	if d.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	token, err := d.ReadToken()
	if err != nil {
		return err
	}
	*value = Number(token.String())
	return nil
}

type Decoder struct {
	dec            *jsontext.Decoder
	number, strict bool
	err            error
}

func NewDecoder(r io.Reader) *Decoder {
	if _, ok := r.(*bytes.Buffer); ok {
		r = struct{ io.Reader }{r}
	}
	return &Decoder{dec: jsontext.NewDecoder(r, jsonv1.DefaultOptionsV1())}
}
func (d *Decoder) UseNumber()             { d.number = true }
func (d *Decoder) DisallowUnknownFields() { d.strict = true }
func (d *Decoder) Decode(value any) error {
	if d.err != nil {
		return d.err
	}
	raw, err := d.dec.ReadValue()
	if err != nil {
		var syntax *jsontext.SyntacticError
		if errors.As(err, &syntax) && syntax.Err == io.ErrUnexpectedEOF {
			d.err = io.ErrUnexpectedEOF
		} else {
			var discard jsonv1.RawMessage
			d.err = jsonv2.UnmarshalDecode(d.dec, &discard, jsonv1.DefaultOptionsV1())
		}
		return d.err
	}
	opts := jsonv1.DefaultOptionsV1()
	if d.number {
		opts = jsonv2.JoinOptions(opts, rawNumbers)
	}
	if d.strict {
		opts = jsonv2.JoinOptions(opts, jsonv2.RejectUnknownMembers(true))
	}
	return jsonv2.Unmarshal(raw, value, opts)
}
