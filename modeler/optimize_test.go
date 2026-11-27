package modeler_test

import (
	"reflect"
	"sort"
	"testing"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/modeler"
)

// sceneGridIndices is the index sequence of the scene grid scenario:
// four triangles (0,1,2), (3,4,5), (0,2,6), (3,5,7) written in a
// locality-hostile order.
var sceneGridIndices = []uint32{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7}

// sceneGridOptimized is the expected reordered sequence: adjacent
// triangles share faces, (0,1,2), (0,2,6), (3,4,5), (3,5,7).
var sceneGridOptimized = []uint32{0, 1, 2, 0, 2, 6, 3, 4, 5, 3, 5, 7}

func TestVertexCacheMisses(t *testing.T) {
	tests := []struct {
		name     string
		indices  []uint32
		capacity int
		want     int
	}{
		{"empty", nil, 3, 0},
		{"noCache", []uint32{0, 0, 0}, 0, 3},
		{"negativeCache", []uint32{0, 0, 0}, -1, 3},
		{"capacityOne", []uint32{0, 0, 1, 0}, 1, 3},
		{"allHits", []uint32{0, 0, 0, 0}, 3, 1},
		// Hand-computed: every vertex reference of the original scene
		// grid order misses a capacity-3 LRU cache.
		{"sceneGridOriginal", sceneGridIndices, 3, 12},
		// Hand-computed: reordered to adjacent shared faces, the four
		// references 0, 2, 3, 5 hit the cache.
		{"sceneGridOptimized", sceneGridOptimized, 3, 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := modeler.VertexCacheMisses(tt.indices, tt.capacity); got != tt.want {
				t.Errorf("VertexCacheMisses() = %d, want %d", got, tt.want)
			}
		})
	}
}

// trianglesOf splits an index sequence into its triangles.
func trianglesOf(indices []uint32) [][3]uint32 {
	tris := make([][3]uint32, len(indices)/3)
	for i := range tris {
		tris[i] = [3]uint32{indices[3*i], indices[3*i+1], indices[3*i+2]}
	}
	return tris
}

// sameTriangles checks that a and b contain the same triangles with the
// same per-triangle vertex order (winding included).
func sameTriangles(a, b []uint32) bool {
	ta, tb := trianglesOf(a), trianglesOf(b)
	if len(ta) != len(tb) {
		return false
	}
	sort.Slice(ta, func(i, j int) bool { return lessTri(ta[i], ta[j]) })
	sort.Slice(tb, func(i, j int) bool { return lessTri(tb[i], tb[j]) })
	for i := range ta {
		if ta[i] != tb[i] {
			return false
		}
	}
	return true
}

func lessTri(a, b [3]uint32) bool {
	for k := 0; k < 3; k++ {
		if a[k] != b[k] {
			return a[k] < b[k]
		}
	}
	return false
}

func TestOptimizeTriangleIndices(t *testing.T) {
	t.Run("sceneGrid", func(t *testing.T) {
		got, err := modeler.OptimizeTriangleIndices(sceneGridIndices, 3)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		if !reflect.DeepEqual(got, sceneGridOptimized) {
			t.Errorf("OptimizeTriangleIndices() = %v, want %v", got, sceneGridOptimized)
		}
		if !sameTriangles(got, sceneGridIndices) {
			t.Errorf("OptimizeTriangleIndices() changed the triangle contents")
		}
	})
	t.Run("empty", func(t *testing.T) {
		got, err := modeler.OptimizeTriangleIndices(nil, 0)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		if len(got) != 0 {
			t.Errorf("OptimizeTriangleIndices() = %v, want empty", got)
		}
	})
	t.Run("singleTriangle", func(t *testing.T) {
		got, err := modeler.OptimizeTriangleIndices([]uint32{5, 6, 7}, 0)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		if !reflect.DeepEqual(got, []uint32{5, 6, 7}) {
			t.Errorf("OptimizeTriangleIndices() = %v, want [5 6 7]", got)
		}
	})
	t.Run("degenerate", func(t *testing.T) {
		// Degenerate faces are kept as atomic units like any other.
		in := []uint32{0, 0, 1, 2, 2, 2, 0, 1, 2}
		got, err := modeler.OptimizeTriangleIndices(in, 0)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		if !sameTriangles(got, in) {
			t.Errorf("OptimizeTriangleIndices() = %v changed the triangle contents of %v", got, in)
		}
	})
	t.Run("notMultipleOf3", func(t *testing.T) {
		if _, err := modeler.OptimizeTriangleIndices([]uint32{0, 1, 2, 3}, 0); err == nil {
			t.Error("OptimizeTriangleIndices() expected an error for a non-multiple of 3 count")
		}
	})
	t.Run("deterministic", func(t *testing.T) {
		a, err := modeler.OptimizeTriangleIndices(sceneGridIndices, 3)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		b, err := modeler.OptimizeTriangleIndices(sceneGridIndices, 3)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("OptimizeTriangleIndices() is not deterministic: %v != %v", a, b)
		}
	})
	t.Run("largeMesh", func(t *testing.T) {
		// A 300x300 quads grid, 180000 triangles, shuffled in a
		// locality-hostile order by interleaving distant triangles.
		const side = 300
		var indices []uint32
		for y := 0; y < side; y++ {
			for x := 0; x < side; x++ {
				v := uint32(y*(side+1) + x)
				indices = append(indices, v, v+1, v+uint32(side+1), v+1, v+uint32(side+1)+1, v+uint32(side+1))
			}
		}
		got, err := modeler.OptimizeTriangleIndices(indices, 16)
		if err != nil {
			t.Fatalf("OptimizeTriangleIndices() error = %v", err)
		}
		if !sameTriangles(got, indices) {
			t.Fatal("OptimizeTriangleIndices() changed the triangle contents")
		}
		before := modeler.VertexCacheMisses(indices, 16)
		after := modeler.VertexCacheMisses(got, 16)
		if after >= before {
			t.Errorf("locality did not improve: before = %d, after = %d", before, after)
		}
	})
}

// newSceneGridDoc builds a document with the scene grid scenario: a
// single indexed TRIANGLES primitive with a material.
func newSceneGridDoc(t *testing.T, indices any) *gltf.Document {
	t.Helper()
	doc := gltf.NewDocument()
	positions := make([][3]float32, 8)
	for i := range positions {
		positions[i] = [3]float32{float32(i), 0, 0}
	}
	positionAccessor := modeler.WritePosition(doc, positions)
	indicesAccessor := modeler.WriteIndices(doc, indices)
	doc.Materials = []*gltf.Material{{Name: "mat"}}
	doc.Meshes = []*gltf.Mesh{{
		Name: "grid",
		Primitives: []*gltf.Primitive{{
			Indices:    gltf.Index(indicesAccessor),
			Attributes: gltf.PrimitiveAttributes{gltf.POSITION: positionAccessor},
			Material:   gltf.Index(0),
		}},
	}}
	return doc
}

func readPrimitiveIndices(t *testing.T, doc *gltf.Document, prim *gltf.Primitive) []uint32 {
	t.Helper()
	indices, err := modeler.ReadIndices(doc, doc.Accessors[*prim.Indices], nil)
	if err != nil {
		t.Fatalf("modeler.ReadIndices() error = %v", err)
	}
	return indices
}

func TestOptimizeLocality(t *testing.T) {
	t.Run("sceneGrid16bit", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		prim := doc.Meshes[0].Primitives[0]
		report, err := modeler.OptimizeLocality(doc, &modeler.LocalityOptions{CacheCapacity: 3})
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		want := &modeler.LocalityReport{
			CacheCapacity: 3,
			Primitives:    1,
			Triangles:     4,
			MissesBefore:  12,
			MissesAfter:   8,
		}
		if !reflect.DeepEqual(report, want) {
			t.Errorf("OptimizeLocality() report = %+v, want %+v", report, want)
		}
		got := readPrimitiveIndices(t, doc, prim)
		want32 := []uint32{0, 1, 2, 0, 2, 6, 3, 4, 5, 3, 5, 7}
		if !reflect.DeepEqual(got, want32) {
			t.Errorf("reordered indices = %v, want %v", got, want32)
		}
		// The component type is preserved.
		if ct := doc.Accessors[*prim.Indices].ComponentType; ct != gltf.ComponentUshort {
			t.Errorf("component type = %v, want %v", ct, gltf.ComponentUshort)
		}
		// Material and attributes are untouched.
		if *prim.Material != 0 {
			t.Errorf("material = %d, want 0", *prim.Material)
		}
		if prim.Attributes[gltf.POSITION] != 0 {
			t.Errorf("POSITION accessor = %d, want 0", prim.Attributes[gltf.POSITION])
		}
	})
	t.Run("sceneGrid32bit", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint32{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		prim := doc.Meshes[0].Primitives[0]
		report, err := modeler.OptimizeLocality(doc, &modeler.LocalityOptions{CacheCapacity: 3})
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		if report.MissesBefore != 12 || report.MissesAfter != 8 {
			t.Errorf("report misses = %d -> %d, want 12 -> 8", report.MissesBefore, report.MissesAfter)
		}
		got := readPrimitiveIndices(t, doc, prim)
		if !reflect.DeepEqual(got, sceneGridOptimized) {
			t.Errorf("reordered indices = %v, want %v", got, sceneGridOptimized)
		}
		if ct := doc.Accessors[*prim.Indices].ComponentType; ct != gltf.ComponentUint {
			t.Errorf("component type = %v, want %v", ct, gltf.ComponentUint)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		prim := doc.Meshes[0].Primitives[0]
		accessor := *prim.Indices
		report, err := modeler.OptimizeLocality(doc, &modeler.LocalityOptions{CacheCapacity: 3, Disable: true})
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		if report.MissesBefore != 12 || report.MissesAfter != 12 {
			t.Errorf("report misses = %d -> %d, want 12 -> 12", report.MissesBefore, report.MissesAfter)
		}
		// The original order is preserved and no accessor is added.
		if *prim.Indices != accessor {
			t.Errorf("indices accessor changed from %d to %d", accessor, *prim.Indices)
		}
		if len(doc.Accessors) != 2 {
			t.Errorf("len(doc.Accessors) = %d, want 2", len(doc.Accessors))
		}
		got := readPrimitiveIndices(t, doc, prim)
		if !reflect.DeepEqual(got, sceneGridIndices) {
			t.Errorf("indices = %v, want original order %v", got, sceneGridIndices)
		}
	})
	t.Run("defaultCapacity", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		report, err := modeler.OptimizeLocality(doc, nil)
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		if report.CacheCapacity != modeler.DefaultVertexCacheCapacity {
			t.Errorf("CacheCapacity = %d, want %d", report.CacheCapacity, modeler.DefaultVertexCacheCapacity)
		}
	})
	t.Run("nilDocument", func(t *testing.T) {
		if _, err := modeler.OptimizeLocality(nil, nil); err == nil {
			t.Error("OptimizeLocality() expected an error for a nil document")
		}
	})
	t.Run("emptyMesh", func(t *testing.T) {
		doc := gltf.NewDocument()
		doc.Meshes = []*gltf.Mesh{{Name: "empty"}}
		report, err := modeler.OptimizeLocality(doc, nil)
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		if report.Primitives != 0 || report.Triangles != 0 {
			t.Errorf("report = %+v, want zero primitives and triangles", report)
		}
	})
	t.Run("nonIndexedPrimitive", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		prim := doc.Meshes[0].Primitives[0]
		prim.Indices = nil
		accessors := len(doc.Accessors)
		report, err := modeler.OptimizeLocality(doc, nil)
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		if report.Primitives != 0 {
			t.Errorf("report.Primitives = %d, want 0", report.Primitives)
		}
		if len(doc.Accessors) != accessors {
			t.Errorf("len(doc.Accessors) = %d, want %d", len(doc.Accessors), accessors)
		}
	})
	t.Run("nonTrianglesPrimitive", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		doc.Meshes[0].Primitives[0].Mode = gltf.PrimitiveLines
		report, err := modeler.OptimizeLocality(doc, nil)
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		if report.Primitives != 0 {
			t.Errorf("report.Primitives = %d, want 0", report.Primitives)
		}
	})
	t.Run("invalidVertexReferences", func(t *testing.T) {
		// Indices beyond the vertex count are opaque identifiers: they
		// are preserved and reordered like any other.
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 300, 400, 500, 0, 2, 6, 300, 500, 7})
		prim := doc.Meshes[0].Primitives[0]
		_, err := modeler.OptimizeLocality(doc, &modeler.LocalityOptions{CacheCapacity: 3})
		if err != nil {
			t.Fatalf("OptimizeLocality() error = %v", err)
		}
		got := readPrimitiveIndices(t, doc, prim)
		want := []uint32{0, 1, 2, 0, 2, 6, 300, 400, 500, 300, 500, 7}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("reordered indices = %v, want %v", got, want)
		}
	})
	t.Run("countNotMultipleOf3", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3})
		accessors := len(doc.Accessors)
		if _, err := modeler.OptimizeLocality(doc, nil); err == nil {
			t.Fatal("OptimizeLocality() expected an error for a non-multiple of 3 count")
		}
		// The document is left unmodified.
		if len(doc.Accessors) != accessors {
			t.Errorf("len(doc.Accessors) = %d, want %d", len(doc.Accessors), accessors)
		}
	})
	t.Run("invalidAccessorIndex", func(t *testing.T) {
		doc := newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
		doc.Meshes[0].Primitives[0].Indices = gltf.Index(42)
		if _, err := modeler.OptimizeLocality(doc, nil); err == nil {
			t.Error("OptimizeLocality() expected an error for an out-of-range accessor")
		}
	})
}

func TestOptimizeLocalityRoundTrip(t *testing.T) {
	newDoc := func() *gltf.Document {
		return newSceneGridDoc(t, []uint16{0, 1, 2, 3, 4, 5, 0, 2, 6, 3, 5, 7})
	}
	doc := newDoc()
	if _, err := modeler.OptimizeLocality(doc, &modeler.LocalityOptions{CacheCapacity: 3}); err != nil {
		t.Fatalf("OptimizeLocality() error = %v", err)
	}
	dir := t.TempDir()
	for _, name := range []string{"scene.gltf", "scene.glb"} {
		path := dir + "/" + name
		var err error
		if name == "scene.glb" {
			err = gltf.SaveBinary(doc, path)
		} else {
			err = gltf.Save(doc, path)
		}
		if err != nil {
			t.Fatalf("gltf.Save(%s) error = %v", name, err)
		}
		read, err := gltf.Open(path)
		if err != nil {
			t.Fatalf("gltf.Open(%s) error = %v", name, err)
		}
		got := readPrimitiveIndices(t, read, read.Meshes[0].Primitives[0])
		if !reflect.DeepEqual(got, sceneGridOptimized) {
			t.Errorf("%s: indices = %v, want %v", name, got, sceneGridOptimized)
		}
		if !sameTriangles(got, sceneGridIndices) {
			t.Errorf("%s: triangle contents changed", name)
		}
	}
}
