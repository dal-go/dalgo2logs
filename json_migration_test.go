package dalgo2logs

import (
	"bytes"
	json "encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Frozen JSON caller algorithm from base bb95aea9; standard codecs are test oracles only.
func legacyParseJSONL(raw []byte, timestampField string) map[string]any {
	var obj map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&obj); err != nil || obj == nil {
		return map[string]any{"parse_status": "malformed", "message": "Unparsed JSONL entry"}
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return map[string]any{"parse_status": "malformed", "message": "Unparsed JSONL entry"}
	}
	data := map[string]any{"parse_status": "parsed"}
	copyValue := func(target string, keys ...string) {
		for _, key := range keys {
			if v, ok := obj[key]; ok && v != nil {
				data[target] = fmt.Sprint(v)
				return
			}
		}
	}
	copyValue("severity", "severity", "level")
	copyValue("message", "message", "msg")
	copyValue("service", "service")
	copyValue("correlation_id", "correlation_id", "trace_id")
	copyValue("order_id", "order_id", "orderId")
	stamp, found := "", false
	keys := []string{"timestamp", "time"}
	if timestampField != "" {
		keys = []string{timestampField}
	}
	for _, key := range keys {
		if v, ok := obj[key]; ok && v != nil {
			found = true
			if timestampField == "" {
				stamp = fmt.Sprint(v)
			} else {
				stamp, _ = v.(string)
			}
			break
		}
	}
	if !found || stamp == "" && timestampField == "" {
		data["parse_status"] = "missing_timestamp"
	} else if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		data["timestamp"] = t.UTC().Format(time.RFC3339Nano)
	} else {
		data["parse_status"] = "invalid_timestamp"
	}
	if severity, ok := data["severity"].(string); ok {
		data["severity"] = strings.ToUpper(severity)
	}
	if _, ok := data["message"]; !ok {
		data["message"] = "Structured entry without message"
	}
	fields, _ := json.Marshal(obj)
	data["fields_json"] = string(fields)
	return data
}

func TestMigrationJSONLCallerParity(t *testing.T) {
	inputs := []string{`{"timestamp":"2026-10-21T00:00:00Z","message":1.234567890123456789,"exp":1.2300e+009,"large":9007199254740993,"neg":-0,"nil":null,"html":"<>&"}` + "\r\n", `{"message":-0.0,"timestamp":"2026-10-21T00:00:00Z"}`, `{"timestamp":1e9999}`, `{"timestamp":"x","message":"a","message":"b"}`, `{} {}`, `null`, `[]`, "{\"message\":\"\xff\"}", `{"message":"\ud800"}`, `{"timestamp":"2026-10-21T00:00:00Z"}`}
	doc := `{"timestamp":"2026-10-21T00:00:00Z","message":"é😀"}`
	for i := 0; i <= len(doc); i++ {
		inputs = append(inputs, doc[:i])
	}
	for i, raw := range inputs {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			for _, field := range []string{"", "timestamp"} {
				got, want := parseJSONL([]byte(raw), field), legacyParseJSONL([]byte(raw), field)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("JSONL contract changed: %#v want %#v", got, want)
				}
			}
		})
	}
}
