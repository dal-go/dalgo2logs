package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"testing"
)

// Frozen actual decoder/validation/close prefix from base bb95aea9. The oracle
// ends before service creation; every accepted JSON fixture rejects its listen.
func legacyConfigBoundary(path string, owned commandIO) (resultErr error) {
	if path == "" {
		return errors.New("--config is required")
	}
	f, err := owned.openConfig(path)
	if err != nil {
		return errors.New("configuration is unavailable")
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			resultErr = errors.Join(resultErr, errors.New("configuration close failed"))
		}
	}()
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	var cfg fileConfig
	if err := decoder.Decode(&cfg); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			return errors.New("configuration contains trailing data")
		}
		return fmt.Errorf("invalid trailing configuration: %w", err)
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:6832"
	}
	host, _, err := net.SplitHostPort(cfg.Listen)
	if err != nil || !loopback(host) {
		return errors.New("listen must use a loopback address and explicit port")
	}
	return nil
}

type migrationConfigReader struct {
	data     string
	err      error
	closes   *int
	closeErr error
}

func (r *migrationConfigReader) Read(p []byte) (int, error) {
	if r.data == "" {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if r.data == "" {
		return n, r.err
	}
	return n, nil
}
func (r *migrationConfigReader) Close() error { *r.closes++; return r.closeErr }
func sameConfigError(t *testing.T, got, want error, sentinel error) {
	t.Helper()
	if got == nil || want == nil || reflect.TypeOf(got) != reflect.TypeOf(want) || got.Error() != want.Error() {
		t.Fatalf("caller error changed: %T:%v want %T:%v", got, got, want, want)
	}
	for _, e := range []error{io.EOF, io.ErrUnexpectedEOF, io.ErrClosedPipe, sentinel} {
		if errors.Is(got, e) != errors.Is(want, e) {
			t.Fatalf("unwrap changed for %v", e)
		}
	}
	var a, b *json.SyntaxError
	if errors.As(got, &a) != errors.As(want, &b) || (a != nil && a.Offset != b.Offset) {
		t.Fatalf("syntax offsets changed: %#v want %#v", a, b)
	}
	var c, d *json.UnmarshalTypeError
	if errors.As(got, &c) != errors.As(want, &d) || !reflect.DeepEqual(c, d) {
		t.Fatalf("typed errors changed: %#v want %#v", c, d)
	}
}
func TestMigrationConfigCallerErrors(t *testing.T) {
	inputs := []string{``, `{`, `{"listen":2}`, `{"listen":"0.0.0.0:6832","unknown":true}`, `{"LISTEN":"0.0.0.0:6832"}`, `{"listen":"127.0.0.1:6832","listen":"0.0.0.0:6832"}`, `{"listen":"0.0.0.0:6832"} {}`, `{"listen":"0.0.0.0:6832"} x`, `{"listen":"0.0.0.0:6832","sources":{"unknown":true}}`, `{"listen":"0.0.0.0:6832","unknown":true,}`, `{"listen":"0.0.0.0:6832","unknown":"\ud800"}`, "{\"listen\":\"0.0.0.0:6832\",\"unknown\":\"\xff\"}"}
	doc := `{"listen":"0.0.0.0:6832","unknown":"é😀"}`
	for i := 0; i <= len(doc); i++ {
		inputs = append(inputs, doc[:i])
	}
	readerFailure := errors.New("synthetic reader failure")
	for i, raw := range inputs {
		for j, re := range []error{io.EOF, readerFailure, io.ErrUnexpectedEOF, fmt.Errorf("wrapped: %w", io.ErrUnexpectedEOF)} {
			for _, closeErr := range []error{nil, errors.New("private close detail")} {
				t.Run(fmt.Sprintf("%d/%d/%t", i, j, closeErr != nil), func(t *testing.T) {
					oldCloses, newCloses := 0, 0
					old := commandIO{openConfig: func(string) (io.ReadCloser, error) { return &migrationConfigReader{raw, re, &oldCloses, closeErr}, nil }}
					got := commandIO{openConfig: func(string) (io.ReadCloser, error) { return &migrationConfigReader{raw, re, &newCloses, closeErr}, nil }, listen: func(string, string) (net.Listener, error) { t.Fatal("configuration reached listener"); return nil, nil }}
					wantErr := legacyConfigBoundary("synthetic", old)
					gotErr := runWithIO("synthetic", got)
					sameConfigError(t, gotErr, wantErr, readerFailure)
					if oldCloses != 1 || newCloses != 1 {
						t.Fatal("configuration close ownership changed")
					}
				})
			}
		}
	}
}
