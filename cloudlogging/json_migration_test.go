package cloudlogging

import (
	"bytes"
	"cloud.google.com/go/logging"
	logpb "cloud.google.com/go/logging/apiv2/loggingpb"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json"
	"errors"
	"fmt"
	mrpb "google.golang.org/genproto/googleapis/api/monitoredres"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"
)

// Frozen JSON caller algorithm from base bb95aea9; standard codecs are test oracles only.
func legacyCanonicalizeJSON(source []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(source))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("cloudlogging: multiple JSON values")
		}
		return nil, err
	}
	return json.Marshal(value)
}
func legacyMarshalEntry(e *logging.Entry) ([]byte, error) {
	if e.HTTPRequest == nil || e.HTTPRequest.Request == nil {
		var request *legacySDKHTTPRequestJSON
		if h := e.HTTPRequest; h != nil {
			request = &legacySDKHTTPRequestJSON{
				RequestSize: h.RequestSize, Status: h.Status, ResponseSize: h.ResponseSize,
				Latency: h.Latency, LocalIP: h.LocalIP, RemoteIP: h.RemoteIP,
				CacheHit: h.CacheHit, CacheValidatedWithOriginServer: h.CacheValidatedWithOriginServer,
				CacheFillBytes: h.CacheFillBytes, CacheLookup: h.CacheLookup,
			}
		}
		// Field order and nulls match logging.Entry at the pinned SDK version.
		return json.Marshal(struct {
			Timestamp      time.Time
			Severity       logging.Severity
			Payload        any
			Labels         map[string]string
			InsertID       string
			HTTPRequest    *legacySDKHTTPRequestJSON
			Operation      *logpb.LogEntryOperation
			LogName        string
			Resource       *mrpb.MonitoredResource
			Trace          string
			SpanID         string
			TraceSampled   bool
			SourceLocation *logpb.LogEntrySourceLocation
		}{e.Timestamp, e.Severity, e.Payload, e.Labels, e.InsertID, request, e.Operation, e.LogName, e.Resource, e.Trace, e.SpanID, e.TraceSampled, e.SourceLocation})
	}
	if e.HTTPRequest.Request.URL == nil {
		return nil, errors.New("cloudlogging: HTTP request URL is missing")
	}
	var request *legacyCanonicalHTTPRequest
	if h := e.HTTPRequest; h != nil {
		request = &legacyCanonicalHTTPRequest{
			RequestSize: h.RequestSize, Status: h.Status, ResponseSize: h.ResponseSize,
			Latency: h.Latency.String(), LocalIP: h.LocalIP, RemoteIP: h.RemoteIP,
			CacheHit: h.CacheHit, CacheValidatedWithOriginServer: h.CacheValidatedWithOriginServer,
			CacheFillBytes: h.CacheFillBytes, CacheLookup: h.CacheLookup,
		}
		if h.Request != nil {
			request.Method = h.Request.Method
			request.URL = h.Request.URL.String()
			request.Proto = h.Request.Proto
			request.Header = h.Request.Header
		}
	}
	return json.Marshal(struct {
		Timestamp      time.Time                     `json:"Timestamp"`
		Severity       logging.Severity              `json:"Severity"`
		Payload        any                           `json:"Payload"`
		Labels         map[string]string             `json:"Labels"`
		InsertID       string                        `json:"InsertID"`
		HTTPRequest    *legacyCanonicalHTTPRequest   `json:"HTTPRequest,omitempty"`
		Operation      *logpb.LogEntryOperation      `json:"Operation,omitempty"`
		LogName        string                        `json:"LogName"`
		Resource       *mrpb.MonitoredResource       `json:"Resource,omitempty"`
		Trace          string                        `json:"Trace"`
		SpanID         string                        `json:"SpanID"`
		TraceSampled   bool                          `json:"TraceSampled"`
		SourceLocation *logpb.LogEntrySourceLocation `json:"SourceLocation,omitempty"`
	}{e.Timestamp, e.Severity, e.Payload, e.Labels, e.InsertID, request, e.Operation, e.LogName, e.Resource, e.Trace, e.SpanID, e.TraceSampled, e.SourceLocation})
}

// legacySDKHTTPRequestJSON is the SDK HTTPRequest encoding when Request is nil. The
// placeholder retains its JSON null without exposing http.Request functions.
type legacySDKHTTPRequestJSON struct {
	Request                        *struct{}
	RequestSize                    int64
	Status                         int
	ResponseSize                   int64
	Latency                        time.Duration
	LocalIP                        string
	RemoteIP                       string
	CacheHit                       bool
	CacheValidatedWithOriginServer bool
	CacheFillBytes                 int64
	CacheLookup                    bool
}

type legacyCanonicalHTTPRequest struct {
	Method                         string      `json:"Method,omitempty"`
	URL                            string      `json:"URL,omitempty"`
	Proto                          string      `json:"Proto,omitempty"`
	Header                         http.Header `json:"Header,omitempty"`
	RequestSize                    int64       `json:"RequestSize"`
	Status                         int         `json:"Status"`
	ResponseSize                   int64       `json:"ResponseSize"`
	Latency                        string      `json:"Latency"`
	LocalIP                        string      `json:"LocalIP,omitempty"`
	RemoteIP                       string      `json:"RemoteIP,omitempty"`
	CacheHit                       bool        `json:"CacheHit"`
	CacheValidatedWithOriginServer bool        `json:"CacheValidatedWithOriginServer"`
	CacheFillBytes                 int64       `json:"CacheFillBytes"`
	CacheLookup                    bool        `json:"CacheLookup"`
}

func sameMigrationError(t *testing.T, got, want error) {
	t.Helper()
	for got != nil || want != nil {
		if got == nil || want == nil || reflect.TypeOf(got) != reflect.TypeOf(want) || got.Error() != want.Error() {
			t.Fatalf("error changed: %T:%v want %T:%v", got, got, want, want)
		}
		if e, ok := want.(*json.SyntaxError); ok && got.(*json.SyntaxError).Offset != e.Offset {
			t.Fatal("syntax offset changed")
		}
		got, want = errors.Unwrap(got), errors.Unwrap(want)
	}
}
func TestMigrationPersonalCanonicalBytes(t *testing.T) {
	inputs := []string{`{"z":1.2345678901234567890123456789,"a":-0,"exp":1.2300e+009,"neg":-0.0,"huge":1e9999,"html":"<>&\u2028\u2029","nil":null}`, `{"x":1,"x":2}`, `{"x":"\ud800"}`, "{\"x\":\"\xff\"}", `null`, `[]`, `{} {}`, `{}x`}
	doc := `{"nested":{"b":1E+09,"a":[]},"text":"é😀"}`
	for i := 0; i <= len(doc); i++ {
		inputs = append(inputs, doc[:i])
	}
	for i, raw := range inputs {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			got, ge := canonicalizeJSON([]byte(raw))
			want, we := legacyCanonicalizeJSON([]byte(raw))
			sameMigrationError(t, ge, we)
			if !bytes.Equal(got, want) {
				t.Fatalf("canonical bytes changed: %s want %s", got, want)
			}
			if ge == nil {
				row, err := mapEntryWithSource(&logging.Entry{Payload: "synthetic"}, "demo-project", got)
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256([]byte("demo-project\x00" + string(want)))
				if row["raw"] != string(want) || row["source_ref"] != "gcl:"+hex.EncodeToString(sum[:]) {
					t.Fatal("source bytes/hash changed")
				}
			}
		})
	}
}
func TestMigrationSDKEntryBytes(t *testing.T) {
	for _, request := range []string{"absent", "nil", "full"} {
		for _, empty := range []bool{false, true} {
			e := serializationFixture()
			e.Payload = map[string]any{"fraction": json.Number("1.234567890123456789"), "exp": json.Number("1E+09"), "neg": json.Number("-0"), "html": "<>&\u2028\u2029", "nil": []string(nil)}
			if empty {
				e.Labels = map[string]string{}
				e.Payload = map[string]any{}
			} else {
				e.Labels = nil
			}
			switch request {
			case "absent":
				e.HTTPRequest = nil
			case "nil":
				e.HTTPRequest.Request = nil
			}
			got, ge := marshalEntry(e)
			want, we := legacyMarshalEntry(e)
			sameMigrationError(t, ge, we)
			if !bytes.Equal(got, want) {
				t.Fatalf("SDK bytes changed: %s want %s", got, want)
			}
			row, err := mapEntry(e, "demo-project")
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte("demo-project\x00" + string(want)))
			if row["raw"] != string(want) || row["source_ref"] != "gcl:"+hex.EncodeToString(sum[:]) {
				t.Fatal("SDK reference changed")
			}
			fields, _ := json.Marshal(e.Payload)
			labels, _ := json.Marshal(e.Labels)
			if row["fields_json"] != string(fields) || row["labels_json"] != string(labels) {
				t.Fatal("SDK projection bytes changed")
			}
		}
	}
}
