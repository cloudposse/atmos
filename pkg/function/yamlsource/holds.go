package yamlsource

import "reflect"

// HoldsTransport reports whether the source transport is still reachable from value, including
// through unexported fields that Public cannot convert, such as the promoted fields of an
// unexported embedded pointer (type Target struct{ *hidden }). A public API whose result type
// it does not control checks the converted result with it and fails rather than return the
// transport. It only reads value. Each pointer, map, and slice is read once, so shared values
// and cycles are safe.
//
//nolint:lintroller // Cannot import perf: schema conditions depend on this leaf package.
func HoldsTransport(value any) bool {
	scan := transportScan{seen: map[identity]bool{}}
	return scan.holds(reflect.ValueOf(value))
}

// transportScan searches a value for the transport; seen holds the pointers, maps, and slices
// already searched.
type transportScan struct {
	seen map[identity]bool
}

func (s *transportScan) holds(rv reflect.Value) bool {
	if !rv.IsValid() {
		return false
	}
	switch rv.Kind() {
	case reflect.String:
		return Contains(rv.String())
	case reflect.Interface:
		return !rv.IsNil() && s.holds(rv.Elem())
	case reflect.Pointer:
		return s.first(rv) && s.holds(rv.Elem())
	default:
		return s.holdsInContainer(rv)
	}
}

// holdsInContainer searches the entries of a map, slice, array, or struct.
func (s *transportScan) holdsInContainer(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.Map:
		return s.first(rv) && s.holdsInMap(rv)
	case reflect.Slice:
		return s.first(rv) && s.holdsInList(rv)
	case reflect.Array:
		return s.holdsInList(rv)
	case reflect.Struct:
		for i := range rv.NumField() {
			if s.holds(rv.Field(i)) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// first reports whether the pointer, map, or slice rv is not nil and has not been searched yet.
func (s *transportScan) first(rv reflect.Value) bool {
	id, ok := identityOf(rv)
	if !ok || s.seen[id] {
		return false
	}
	s.seen[id] = true
	return true
}

func (s *transportScan) holdsInMap(rv reflect.Value) bool {
	for iter := rv.MapRange(); iter.Next(); {
		if s.holds(iter.Key()) || s.holds(iter.Value()) {
			return true
		}
	}
	return false
}

func (s *transportScan) holdsInList(rv reflect.Value) bool {
	for i := range rv.Len() {
		if s.holds(rv.Index(i)) {
			return true
		}
	}
	return false
}
