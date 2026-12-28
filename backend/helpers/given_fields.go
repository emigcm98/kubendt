package helpers

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// givenFields is the fields an entry of a modify's update gives, by their
// JSON names. One left out stays as it is, which an empty one does not.
type givenFields []string

// decodeGiven reads an entry, refusing a field it does not know.
func decodeGiven(data []byte, into any) (givenFields, error) {
	strict := json.NewDecoder(bytes.NewReader(data))
	strict.DisallowUnknownFields()
	if err := strict.Decode(into); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	var given givenFields
	for name := range fields {
		given = append(given, name)
	}
	return given, nil
}

// encodeGiven writes the given fields of an entry alone, an empty list or map
// as one and not as null.
func encodeGiven(entry any, given givenFields) ([]byte, error) {
	out := bytes.NewBufferString("{")
	v := reflect.ValueOf(entry)
	for i := range v.NumField() {
		name := jsonName(v.Type().Field(i))
		if name == "" || !given.names(name) {
			continue
		}
		raw, err := json.Marshal(v.Field(i).Interface())
		if err != nil {
			return nil, err
		}
		if string(raw) == "null" {
			switch v.Field(i).Kind() {
			case reflect.Slice:
				raw = []byte("[]")
			case reflect.Map:
				raw = []byte("{}")
			}
		}
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		key, _ := json.Marshal(name)
		out.Write(append(append(key, ':'), raw...))
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func (g givenFields) names(field string) bool {
	return slices.ContainsFunc(g, func(name string) bool { return strings.EqualFold(name, field) })
}

// jsonName is what a struct's field is called in JSON, "" for one that is not
// in it.
func jsonName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "-" {
		return ""
	}
	return name
}

// overlay is on with the given fields of with.
func overlay[T any](on, with T, given givenFields) T {
	from, to := reflect.ValueOf(with), reflect.ValueOf(&on).Elem()
	for i := range from.NumField() {
		if name := jsonName(from.Type().Field(i)); name != "" && given.names(name) {
			to.Field(i).Set(from.Field(i))
		}
	}
	return on
}
