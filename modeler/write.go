// Package modeler implements helper methods to write common glTF entities
// (indices, positions, colors, ...) into buffers.
package modeler

import (
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"io"
	"math"
	"reflect"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/binary"
)

// WriteIndices adds a new INDICES accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WriteIndices(doc *gltf.Document, data any) int {
	switch data.(type) {
	case []uint16, []uint32:
	default:
		panic(fmt.Sprintf("modeler.WriteIndices: invalid type %T", data))
	}
	return WriteAccessor(doc, gltf.TargetElementArrayBuffer, data)
}

// WriteNormal adds a new NORMAL accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WriteNormal(doc *gltf.Document, data [][3]float32) int {
	return WriteAccessor(doc, gltf.TargetArrayBuffer, data)
}

// WriteTangent adds a new TANGENT accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WriteTangent(doc *gltf.Document, data [][4]float32) int {
	return WriteAccessor(doc, gltf.TargetArrayBuffer, data)
}

// WriteTextureCoord adds a new TEXTURECOORD accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WriteTextureCoord(doc *gltf.Document, data any) int {
	normalized, err := checkTextureCoord(data)
	if err != nil {
		panic(err)
	}
	index := WriteAccessor(doc, gltf.TargetArrayBuffer, data)
	doc.Accessors[index].Normalized = normalized
	return index
}

func checkTextureCoord(data any) (bool, error) {
	var normalized bool
	switch data.(type) {
	case [][2]uint8, [][2]uint16:
		normalized = true
	case [][2]float32:
	default:
		return false, fmt.Errorf("invalid type %T", data)
	}
	return normalized, nil
}

// WriteWeights adds a new WEIGHTS accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WriteWeights(doc *gltf.Document, data any) int {
	normalized, err := checkWeights(data)
	if err != nil {
		panic(err)
	}
	index := WriteAccessor(doc, gltf.TargetArrayBuffer, data)
	doc.Accessors[index].Normalized = normalized
	return index
}

func checkWeights(data any) (bool, error) {
	var normalized bool
	switch data.(type) {
	case [][4]uint8, [][4]uint16:
		normalized = true
	case [][4]float32:
	default:
		return false, fmt.Errorf("invalid type %T", data)
	}
	return normalized, nil
}

// WriteJoints adds a new JOINTS accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WriteJoints(doc *gltf.Document, data any) int {
	err := checkJoints(data)
	if err != nil {
		panic(err)
	}
	return WriteAccessor(doc, gltf.TargetArrayBuffer, data)
}

func checkJoints(data any) error {
	switch data.(type) {
	case [][4]uint8, [][4]uint16:
	default:
		return fmt.Errorf("invalid type %T", data)
	}
	return nil
}

// WritePosition adds a new POSITION accessor to doc
// and fills the last buffer with data.
// If success it returns the index of the new accessor.
func WritePosition(doc *gltf.Document, data [][3]float32) int {
	index := WriteAccessor(doc, gltf.TargetArrayBuffer, data)
	min, max := minMaxFloat32(data)
	doc.Accessors[index].Min = min[:]
	doc.Accessors[index].Max = max[:]
	return index
}

func minMaxFloat32(data [][3]float32) ([3]float64, [3]float64) {
	min := [3]float64{math.MaxFloat64, math.MaxFloat64, math.MaxFloat64}
	max := [3]float64{-math.MaxFloat64, -math.MaxFloat64, -math.MaxFloat64}
	for _, v := range data {
		for i, x := range v {
			min[i] = math.Min(float64(min[i]), float64(x))
			max[i] = math.Max(float64(max[i]), float64(x))
		}
	}
	return min, max
}

// WriteColor adds a new COLOR accessor to doc
// and fills the buffer with data.
// If success it returns the index of the new accessor.
func WriteColor(doc *gltf.Document, data any) int {
	normalized, err := checkColor(data)
	if err != nil {
		panic(err)
	}
	index := WriteAccessor(doc, gltf.TargetArrayBuffer, data)
	doc.Accessors[index].Normalized = normalized
	return index
}

func checkColor(data any) (bool, error) {
	var normalized bool
	switch data.(type) {
	case []color.RGBA, []color.RGBA64, [][4]uint8, [][3]uint8, [][4]uint16, [][3]uint16:
		normalized = true
	case [][3]float32, [][4]float32:
	default:
		return false, fmt.Errorf("invalid type %T", data)
	}
	return normalized, nil
}

// WriteImage adds a new image to doc
// and fills the buffer with the image data.
// If success it returns the index of the new image.
func WriteImage(doc *gltf.Document, name string, mimeType string, r io.Reader) (int, error) {
	var data []byte
	switch r := r.(type) {
	case *bytes.Buffer:
		data = r.Bytes()
	default:
		var err error
		data, err = io.ReadAll(r)
		if err != nil {
			return 0, err
		}
	}
	index := WriteBufferView(doc, gltf.TargetNone, data)
	doc.Images = append(doc.Images, &gltf.Image{
		Name:       name,
		MimeType:   mimeType,
		BufferView: gltf.Index(index),
	})
	return len(doc.Images) - 1, nil
}

// WriteAccessor adds a new Accessor to doc
// and fills the buffer with the data.
// Returns the index of the new accessor.
func WriteAccessor(doc *gltf.Document, target gltf.Target, data any) int {
	ensurePadding(doc)
	index := WriteBufferView(doc, target, data)
	c, a, l := binary.Type(data)
	doc.Accessors = append(doc.Accessors, &gltf.Accessor{
		BufferView:    gltf.Index(index),
		ByteOffset:    0,
		ComponentType: c,
		Type:          a,
		Count:         l,
	})
	return len(doc.Accessors) - 1
}

// WriteAccessorsInterleaved adds as many accessors as
// elements in data all pointing to the same interleaved buffer view
// and fills the buffer with the data.
// Returns an slice with the indices of the newly created accessors,
// with the same order as data or an error if the data elements
// don´t have all the same length.
func WriteAccessorsInterleaved(doc *gltf.Document, data ...any) ([]int, error) {
	ensurePadding(doc)
	index, err := WriteBufferViewInterleaved(doc, data...)
	if err != nil {
		return nil, err
	}
	indices := make([]int, len(data))
	var byteOffset int
	for i, d := range data {
		c, t, l := binary.Type(d)
		doc.Accessors = append(doc.Accessors, &gltf.Accessor{
			BufferView:    gltf.Index(index),
			ByteOffset:    byteOffset,
			ComponentType: c,
			Type:          t,
			Count:         l,
		})
		byteOffset += gltf.SizeOfElement(c, t)
		indices[i] = len(doc.Accessors) - 1
	}
	return indices, nil
}

// PrimitiveAttribute holds the data referenced by a gltf.PrimitiveAttributes entry.
type PrimitiveAttribute struct {
	Name string
	Data any
}

// WritePrimitiveAttributes write all the primitives attributes to doc as interleaved data.
// Returns an attribute map that can be directly used as a primitive attributes.
func WritePrimitiveAttributes(doc *gltf.Document, attr ...PrimitiveAttribute) (gltf.PrimitiveAttributes, error) {
	type attrProps struct {
		Name       string
		Normalized bool
	}
	data := make([]any, 0, len(attr))
	props := make([]attrProps, 0, len(attr))
	var min, max [3]float64
	var err error
	for _, a := range attr {
		if sliceLength(a.Data) == 0 {
			continue
		}
		var normalized bool
		switch a.Name {
		case gltf.POSITION:
			if v, ok := a.Data.([][3]float32); ok {
				min, max = minMaxFloat32(v)
			} else {
				err = fmt.Errorf("invalid type %T", data)
			}
		case gltf.TEXCOORD_0, gltf.TEXCOORD_1:
			normalized, err = checkTextureCoord(a.Data)
		case gltf.WEIGHTS_0:
			normalized, err = checkWeights(a.Data)
		case gltf.JOINTS_0:
			err = checkJoints(a.Data)
		case gltf.COLOR_0:
			normalized, err = checkColor(a.Data)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.Name, err)
		}
		data = append(data, a.Data)
		props = append(props, attrProps{Name: a.Name, Normalized: normalized})
	}
	indices, err := WriteAccessorsInterleaved(doc, data...)
	if err != nil {
		return nil, err
	}
	attrs := make(gltf.PrimitiveAttributes, len(props))
	for i, index := range indices {
		prop := props[i]
		attrs[prop.Name] = index
		doc.Accessors[index].Normalized = prop.Normalized
	}
	if pos, ok := attrs[gltf.POSITION]; ok {
		doc.Accessors[pos].Min = min[:]
		doc.Accessors[pos].Max = max[:]
	}
	return attrs, nil
}

// WriteBufferViewInterleaved adds a new BufferView to doc
// and fills the buffer with one or more vertex attribute.
// If success it returns the index of the new buffer view.
// Returns the index of the new buffer view or an error if the data elements
// don´t have all the same length.
func WriteBufferViewInterleaved(doc *gltf.Document, data ...any) (int, error) {
	return writeBufferViews(doc, gltf.TargetArrayBuffer, data...)
}

// WriteSparseAccessor adds a new sparse Accessor to doc
// and fills the last buffer with the sparse indices and values data.
// The accessor has no base buffer view, so the elements
// not referenced by indices are initialized to zero.
//
// count is the total number of elements referenced by the accessor.
// indices must be strictly increasing, without duplicated elements,
// and all its elements must be less than count.
// values must be a slice with the same length as indices.
// The component type of the indices is selected to be the
// smallest unsigned integer type that can store the maximum index.
//
// If success it returns the index of the new accessor.
func WriteSparseAccessor(doc *gltf.Document, target gltf.Target, count int, indices []uint32, values any) (int, error) {
	return writeSparseAccessor(doc, target, nil, count, indices, values)
}

// WriteSparseAccessorWithBase adds a new sparse Accessor to doc
// with a dense base and fills the last buffer with the base,
// the sparse indices and the values data.
// The elements not referenced by indices are initialized with the base data.
//
// base must be a slice of the same element type as values.
// indices must be strictly increasing, without duplicated elements,
// and all its elements must be less than the base length.
// values must be a slice with the same length as indices.
//
// If success it returns the index of the new accessor.
func WriteSparseAccessorWithBase(doc *gltf.Document, target gltf.Target, base any, indices []uint32, values any) (int, error) {
	v := reflect.ValueOf(base)
	if !v.IsValid() || v.Kind() != reflect.Slice {
		return 0, fmt.Errorf("gltf: sparse base must be a slice but got %T", base)
	}
	return writeSparseAccessor(doc, target, base, v.Len(), indices, values)
}

func writeSparseAccessor(doc *gltf.Document, target gltf.Target, base any, count int, indices []uint32, values any) (int, error) {
	c, t, err := checkSparseValues(count, indices, values)
	if err != nil {
		return 0, err
	}
	acr := &gltf.Accessor{
		ComponentType: c,
		Type:          t,
		Count:         count,
	}
	if base != nil {
		bc, bt, bl, err := accessorType(base)
		if err != nil {
			return 0, fmt.Errorf("gltf: invalid sparse base: %w", err)
		}
		if bc != c || bt != t {
			return 0, fmt.Errorf("gltf: sparse base type %T does not match values type %T", base, values)
		}
		if bl != count {
			return 0, fmt.Errorf("gltf: sparse base length %d does not match count %d", bl, count)
		}
		ensurePadding(doc)
		acr.BufferView = gltf.Index(WriteBufferView(doc, target, base))
	}
	indicesData, indicesComponentType := sparseIndicesData(indices)
	ensurePadding(doc)
	indicesBufferView := WriteBufferView(doc, gltf.TargetNone, indicesData)
	ensurePadding(doc)
	valuesBufferView := WriteBufferView(doc, gltf.TargetNone, values)
	acr.Sparse = &gltf.Sparse{
		Count: len(indices),
		Indices: gltf.SparseIndices{
			BufferView:    indicesBufferView,
			ComponentType: indicesComponentType,
		},
		Values: gltf.SparseValues{
			BufferView: valuesBufferView,
		},
	}
	if min, max, ok := sparseMinMax(base, count, indices, values); ok {
		acr.Min = min
		acr.Max = max
	}
	doc.Accessors = append(doc.Accessors, acr)
	return len(doc.Accessors) - 1, nil
}

// checkSparseValues validates the sparse accessor invariants and
// returns the glTF types associated with values.
func checkSparseValues(count int, indices []uint32, values any) (gltf.ComponentType, gltf.AccessorType, error) {
	if count < 1 || count > math.MaxUint32 {
		return 0, 0, fmt.Errorf("gltf: sparse accessor count %d out of range [1, %d]", count, uint64(math.MaxUint32))
	}
	if len(indices) == 0 {
		return 0, 0, errors.New("gltf: sparse accessor requires at least one index")
	}
	c, t, l, err := accessorType(values)
	if err != nil {
		return 0, 0, fmt.Errorf("gltf: invalid sparse values: %w", err)
	}
	if l != len(indices) {
		return 0, 0, fmt.Errorf("gltf: sparse values length %d does not match indices length %d", l, len(indices))
	}
	for i, index := range indices {
		if index >= uint32(count) {
			return 0, 0, fmt.Errorf("gltf: sparse index %d out of range [0, %d)", index, count)
		}
		if i > 0 && index <= indices[i-1] {
			return 0, 0, fmt.Errorf("gltf: sparse indices must be strictly increasing, but got %d after %d", index, indices[i-1])
		}
	}
	return c, t, nil
}

// accessorType returns the glTF types associated with data,
// converting binary.Type panics into errors.
func accessorType(data any) (c gltf.ComponentType, t gltf.AccessorType, count int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("gltf: %v", r)
		}
	}()
	c, t, count = binary.Type(data)
	return
}

// sparseIndicesData returns the indices data encoded with the
// smallest unsigned integer component type that can store
// the maximum index. indices must not be empty.
func sparseIndicesData(indices []uint32) (any, gltf.ComponentType) {
	switch last := indices[len(indices)-1]; {
	case last <= math.MaxUint8:
		data := make([]uint8, len(indices))
		for i, x := range indices {
			data[i] = uint8(x)
		}
		return data, gltf.ComponentUbyte
	case last <= math.MaxUint16:
		data := make([]uint16, len(indices))
		for i, x := range indices {
			data[i] = uint16(x)
		}
		return data, gltf.ComponentUshort
	default:
		data := make([]uint32, len(indices))
		copy(data, indices)
		return data, gltf.ComponentUint
	}
}

// sparseMinMax returns the min and max values of the effective data of a
// sparse accessor, that is, the base data with the sparse values applied.
// It returns false if values is not a float32 slice.
func sparseMinMax(base any, count int, indices []uint32, values any) ([]float64, []float64, bool) {
	var components int
	switch values.(type) {
	case []float32:
		components = 1
	case [][2]float32:
		components = 2
	case [][3]float32:
		components = 3
	case [][4]float32:
		components = 4
	default:
		return nil, nil, false
	}
	min := make([]float64, components)
	max := make([]float64, components)
	for i := range min {
		min[i] = math.MaxFloat64
		max[i] = -math.MaxFloat64
	}
	acc := func(el reflect.Value) {
		for j := 0; j < components; j++ {
			var f float64
			if components == 1 {
				f = el.Float()
			} else {
				f = el.Index(j).Float()
			}
			min[j] = math.Min(min[j], f)
			max[j] = math.Max(max[j], f)
		}
	}
	if base == nil {
		// Elements not overridden by the sparse values are zero.
		if len(indices) < count {
			for j := 0; j < components; j++ {
				min[j] = math.Min(min[j], 0)
				max[j] = math.Max(max[j], 0)
			}
		}
	} else {
		v := reflect.ValueOf(base)
		next := 0
		for i := 0; i < v.Len(); i++ {
			if next < len(indices) && indices[next] == uint32(i) {
				next++
				continue
			}
			acc(v.Index(i))
		}
	}
	v := reflect.ValueOf(values)
	for i := 0; i < v.Len(); i++ {
		acc(v.Index(i))
	}
	return min, max, true
}

// WriteBufferView adds a new BufferView to doc
// and fills the buffer with the data.
// Returns the index of the new buffer view.
func WriteBufferView(doc *gltf.Document, target gltf.Target, data any) int {
	index, _ := writeBufferViews(doc, target, data)
	return index
}

func writeBufferViews(doc *gltf.Document, target gltf.Target, data ...any) (int, error) {
	var refLength, stride, size int
	for i, d := range data {
		c, a, l := binary.Type(d)
		if i == 0 {
			refLength = l
		} else if refLength != l {
			return 0, errors.New("gltf: interleaved data shall have the same number of elements in all chunks")
		}
		sizeOfElement := gltf.SizeOfElement(c, a)
		size += l * sizeOfElement
		if len(data) > 1 {
			stride += sizeOfElement
		} else if target == gltf.TargetArrayBuffer && c.ByteSize()*a.Components() != sizeOfElement {
			stride = sizeOfElement
		}
	}
	buffer := lastBuffer(doc)
	offset := len(buffer.Data)
	buffer.ByteLength += size
	buffer.Data = append(buffer.Data, make([]byte, size)...)
	dataOffset := offset
	for _, d := range data {
		// Cannot return error as the buffer has enough size and the data type is controlled.
		_ = binary.Write(buffer.Data[dataOffset:], stride, d)
		c, a, _ := binary.Type(d)
		dataOffset += gltf.SizeOfElement(c, a)
	}
	bufferView := &gltf.BufferView{
		Buffer:     len(doc.Buffers) - 1,
		ByteLength: size,
		ByteOffset: offset,
		ByteStride: stride,
		Target:     target,
	}
	doc.BufferViews = append(doc.BufferViews, bufferView)
	return len(doc.BufferViews) - 1, nil
}

func ensurePadding(doc *gltf.Document) {
	buffer := lastBuffer(doc)
	padding := getPadding(len(buffer.Data))
	buffer.Data = append(buffer.Data, make([]byte, padding)...)
	buffer.ByteLength += padding
}

func lastBuffer(doc *gltf.Document) *gltf.Buffer {
	if len(doc.Buffers) == 0 {
		doc.Buffers = append(doc.Buffers, new(gltf.Buffer))
	}
	return doc.Buffers[len(doc.Buffers)-1]
}

func getPadding(offset int) int {
	padAlign := offset % 4
	if padAlign == 0 {
		return 0
	}
	return 4 - padAlign
}

func sliceLength(data any) int {
	if data == nil {
		return 0
	}
	v := reflect.ValueOf(data)
	if v.IsNil() {
		return 0
	}
	if v.Kind() != reflect.Slice {
		panic(fmt.Sprintf("gltf: expecting a slice but got %s", v.Kind()))
	}
	return v.Len()
}
