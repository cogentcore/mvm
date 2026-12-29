package vm

import (
	"reflect"
	"sync"
	"unsafe"

	"github.com/cogentcore/mvm/internal/derive"
	"github.com/cogentcore/mvm/internal/runtype"
	"github.com/cogentcore/mvm/mtype"
)

// bridgeStructEmbedIface builds, on demand, a reserved synth rtype over the
// struct's layout whose methods forward to the embedded interface field's
// value, then re-types the arg to it so the native callee can invoke the promoted methods.
//
// The work is gated to the rare miss path and memoized per (layout, target).

type structEmbedKey struct {
	layout, target reflect.Type
	field          int // carrier field index; the synth methods forward to it
}

// structEmbedIfaceCache memoizes the synth rtype per key.
var structEmbedIfaceCache sync.Map // structEmbedKey -> synthRtype

// synthRtype holds a reflect.Type in structEmbedIfaceCache, asserted as a
// struct, since an assertion to reflect.Type fails under goscript.
type synthRtype struct{ t reflect.Type }

func (m *Machine) bridgeStructEmbedIface(rv reflect.Value, target reflect.Type) reflect.Value {
	if !rv.IsValid() || rv.Kind() != reflect.Struct ||
		target.Kind() != reflect.Interface || target.NumMethod() == 0 {
		return reflect.Value{}
	}
	layout := rv.Type()
	if layout.Implements(target) {
		// The normal path is correct for a compiled type. reflect.StructOf makes
		// the methods of embedded interfaces as stubs that panic.
		if layout.Name() != "" || runtype.IsSynth(layout) {
			return reflect.Value{}
		}
		return m.bridgeStructOf(rv)
	}
	// The carrier field is found by the dynamic value, so this runs outside the cache.
	fieldIdx := m.embedFieldSatisfying(rv, target)
	if fieldIdx < 0 {
		return reflect.Value{}
	}
	key := structEmbedKey{layout, target, fieldIdx}
	var synthRT reflect.Type
	if e, ok := structEmbedIfaceCache.Load(key); ok {
		synthRT = e.(synthRtype).t
	} else {
		synthRT = m.buildStructEmbedSynth(layout, target, fieldIdx)
		structEmbedIfaceCache.Store(key, synthRtype{synthRT})
	}
	if synthRT == nil {
		return reflect.Value{}
	}
	return retypeStruct(rv, synthRT)
}

// bridgeStructOf returns rv, which has an anonymous struct type, with a type that
// has callable methods for those of all of its embedded interfaces, or the zero
// Value if it embeds none, or has another method that this does not make.
func (m *Machine) bridgeStructOf(rv reflect.Value) reflect.Value {
	layout := rv.Type()
	key := structEmbedKey{layout: layout, field: -1}
	e, ok := structEmbedIfaceCache.Load(key)
	if !ok {
		e = synthRtype{m.buildStructOfSynth(layout)}
		structEmbedIfaceCache.Store(key, e)
	}
	rt := e.(synthRtype).t
	if rt == nil {
		return reflect.Value{}
	}
	return retypeStruct(rv, rt)
}

func (m *Machine) buildStructOfSynth(layout reflect.Type) reflect.Type {
	fields := map[string]int{} // by method; -1 if it is ambiguous, and thus not promoted
	meths := map[string]reflect.Method{}
	for i := range layout.NumField() {
		f := layout.Field(i)
		if !f.Anonymous || f.Type.Kind() != reflect.Interface {
			continue
		}
		for meth := range f.Type.Methods() {
			if _, dup := fields[meth.Name]; dup {
				fields[meth.Name] = -1
				continue
			}
			fields[meth.Name], meths[meth.Name] = i, meth
		}
	}
	names := runtype.TypeMethodNames(layout)
	for _, name := range names {
		if i, ok := fields[name]; !ok || i < 0 {
			return nil // promoted from an embedded struct
		}
	}
	if len(names) == 0 || len(names) > runtype.MaxMethods {
		return nil
	}
	res, err := runtype.ReserveMethodsCap(layout, layout.String(), "", len(names))
	if err != nil {
		return nil
	}
	return m.fillEmbedSynth(res, names, fields, meths)
}

// fillEmbedSynth adds the methods with the given names to the reserved type. Each
// calls the method of the field with the index in fields.
func (m *Machine) fillEmbedSynth(res *runtype.Reservation, names []string, fields map[string]int, meths map[string]reflect.Method) reflect.Type {
	specs := make([]synthMethodSpec, 0, len(names))
	for _, name := range names {
		sig := meths[name].Type // interface method type: no receiver
		spec := synthMethodSpec{
			name:    name,
			method:  mtype.Method{Index: -1, Path: []int{fields[name]}, Rtype: sig},
			form:    recvFormFor(res.Type(), false, false),
			pkgName: meths[name].PkgPath,
		}
		if !spec.resolveDispatch(derive.EraseSynthIfaceParams(sig), sig) {
			return nil
		}
		specs = append(specs, spec)
	}
	synthT := &mtype.Type{Rtype: res.Type()} // Kind() derives Struct from Rtype
	if err := m.fillSynthMethods(res, toSynthMethods(m, synthT, specs)); err != nil {
		return nil
	}
	embedSynthFields.Store(res.Type(), fields)
	return res.Type()
}

// embedSynthFields has the map from method name to field index of the types that
// fillEmbedSynth has made. An interpreted call uses the field directly.
var embedSynthFields sync.Map // reflect.Type -> map[string]int

// unwrapEmbedSynth returns the embedded interface value of v that has the promoted
// method with the given name, if v has a type that fillEmbedSynth has made, or v.
func unwrapEmbedSynth(v Value, name string) Value {
	for !v.IsIface() {
		rv := v.Reflect()
		if rv.IsValid() && rv.Kind() == reflect.Interface {
			rv = rv.Elem()
		}
		if !rv.IsValid() || rv.Kind() != reflect.Struct || !runtype.IsSynth(rv.Type()) {
			break
		}
		fields, ok := embedSynthFields.Load(rv.Type())
		if !ok {
			break
		}
		i, ok := fields.(map[string]int)[name]
		if !ok {
			break
		}
		v = FromReflect(runtype.Exportable(rv.Field(i)))
	}
	return v
}

func (m *Machine) buildStructEmbedSynth(layout, target reflect.Type, fieldIdx int) reflect.Type {
	res, err := runtype.ReserveMethodsCap(layout, layout.String(), "", target.NumMethod())
	if err != nil {
		return nil
	}
	names := make([]string, 0, target.NumMethod())
	fields, meths := map[string]int{}, map[string]reflect.Method{}
	for meth := range target.Methods() {
		names = append(names, meth.Name)
		fields[meth.Name], meths[meth.Name] = fieldIdx, meth
	}
	return m.fillEmbedSynth(res, names, fields, meths)
}

func (m *Machine) embedFieldSatisfying(rv reflect.Value, target reflect.Type) int {
	embedded := -1 // the only embedded interface, which may be nil
	for i := 0; i < rv.NumField(); i++ {
		if rv.Type().Field(i).Type.Kind() != reflect.Interface {
			continue
		}
		concrete := dynamicConcrete(runtype.Exportable(rv.Field(i)))
		if concrete.IsValid() && concrete.Type().Implements(target) {
			return i
		}
		if rv.Type().Field(i).Anonymous {
			if embedded >= 0 {
				return -1
			}
			embedded = i
		}
	}
	if embedded >= 0 && !dynamicConcrete(runtype.Exportable(rv.Field(embedded))).IsValid() {
		return embedded
	}
	return -1
}

func dynamicConcrete(fv reflect.Value) reflect.Value {
	if !fv.IsValid() {
		return reflect.Value{}
	}
	if fv.Kind() == reflect.Interface {
		if fv.IsNil() {
			return reflect.Value{}
		}
		fv = unwrapIface(fv)
	}
	if fv.IsValid() && fv.Type() == ifaceRtype {
		return runtype.Exportable(fv).Interface().(Iface).Val.Reflect()
	}
	return fv
}

func retypeStruct(rv reflect.Value, synthRT reflect.Type) reflect.Value {
	rv = runtype.Exportable(rv)
	if rv.CanAddr() {
		return reflect.NewAt(synthRT, unsafe.Pointer(rv.UnsafeAddr())).Elem()
	}
	tmp := reflect.New(rv.Type()).Elem()
	tmp.Set(rv)
	return reflect.NewAt(synthRT, tmp.Addr().UnsafePointer()).Elem()
}
