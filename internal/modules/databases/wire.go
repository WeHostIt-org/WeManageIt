package databases

import (
	"reflect"
	"strings"
)

// fillLists gives every nil list the JSON always carries (a slice field
// without omitempty) an empty one, through structs, pointers and lists,
// so a response says [] and never null: a page reads a list's length
// without checking for null first. v must be a pointer. It only writes
// where a list is nil, so values already filled are only read.
func fillLists(v any) {
	fill(reflect.ValueOf(v))
}

func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			fill(v.Elem())
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			fill(v.Index(i))
		}
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			fv := v.Field(i)
			if alwaysList(f) && fv.IsNil() && fv.CanSet() {
				fv.Set(reflect.MakeSlice(f.Type, 0, 0))
			}
			fill(fv)
		}
	}
}

// alwaysList reports whether a field is a list the JSON always carries:
// a slice (not bytes) without omitempty, and not left out with "-".
func alwaysList(f reflect.StructField) bool {
	if f.Type.Kind() != reflect.Slice || f.Type.Elem().Kind() == reflect.Uint8 {
		return false
	}
	tag := f.Tag.Get("json")
	if tag == "-" {
		return false
	}
	_, opts, _ := strings.Cut(tag, ",")
	for _, o := range strings.Split(opts, ",") {
		if o == "omitempty" || o == "omitzero" {
			return false
		}
	}
	return true
}
