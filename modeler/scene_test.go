package modeler_test

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/modeler"
)

const sqrtHalf = 0.7071067811865476

func newIndexedTriangleDoc() *gltf.Document {
	doc := gltf.NewDocument()
	pos := modeler.WritePosition(doc, [][3]float32{
		{0, 0, 0},
		{1, 0, 0},
		{0, 1, 0},
	})
	norm := modeler.WriteNormal(doc, [][3]float32{
		{0, 1, 0},
		{0, 1, 0},
		{0, 1, 0},
	})
	idx := modeler.WriteIndices(doc, []uint16{0, 1, 2})
	doc.Meshes = []*gltf.Mesh{{
		Name: "Triangle",
		Primitives: []*gltf.Primitive{{
			Attributes: gltf.PrimitiveAttributes{
				gltf.POSITION: pos,
				gltf.NORMAL:   norm,
			},
			Indices: gltf.Index(idx),
		}},
	}}
	return doc
}

func singleScene(doc *gltf.Document, roots ...int) {
	doc.Scenes = []*gltf.Scene{{Nodes: roots}}
	doc.Scene = gltf.Index(0)
}

func approx3(a [3]float32, b [3]float32) bool {
	for i := range a {
		if math.Abs(float64(a[i]-b[i])) > 1e-6 {
			return false
		}
	}
	return true
}

func assertVec3(t *testing.T, what string, got, want [3]float32) {
	t.Helper()
	if !approx3(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestYUpToZUp(t *testing.T) {
	tests := []struct {
		in, want [3]float64
	}{
		{[3]float64{0, 1, 0}, [3]float64{0, 0, 1}},
		{[3]float64{0, 0, 1}, [3]float64{0, -1, 0}},
		{[3]float64{1, 0, 0}, [3]float64{1, 0, 0}},
	}
	for _, tt := range tests {
		if got := modeler.YUpToZUp(tt.in); got != tt.want {
			t.Errorf("YUpToZUp(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestReadZUpScene_Orientation(t *testing.T) {
	doc := newIndexedTriangleDoc()
	doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0)}}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Primitives) != 1 {
		t.Fatalf("got %d primitives, want 1", len(got.Primitives))
	}
	prim := got.Primitives[0]
	// glTF (0, 1, 0) is up; in Z-up it must be (0, 0, 1).
	assertVec3(t, "Positions[2]", prim.Positions[2], [3]float32{0, 0, 1})
	// glTF (0, 0, 0) and (1, 0, 0) stay on the ground plane.
	assertVec3(t, "Positions[0]", prim.Positions[0], [3]float32{0, 0, 0})
	assertVec3(t, "Positions[1]", prim.Positions[1], [3]float32{1, 0, 0})
	// The +Y normal becomes +Z and stays unit length.
	for i, n := range prim.Normals {
		assertVec3(t, "Normals", n, [3]float32{0, 0, 1})
		if l := math.Sqrt(float64(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])); math.Abs(l-1) > 1e-6 {
			t.Errorf("normal %d length = %v, want 1", i, l)
		}
	}
	if !prim.HasNormals() {
		t.Error("HasNormals() = false, want true")
	}
	if prim.Mirrored {
		t.Error("Mirrored = true for an identity transform")
	}
	if prim.NodeIndex != 0 || prim.MeshIndex != 0 || prim.PrimitiveIndex != 0 {
		t.Errorf("attribution = node %d mesh %d primitive %d, want 0/0/0",
			prim.NodeIndex, prim.MeshIndex, prim.PrimitiveIndex)
	}
	if !reflect.DeepEqual(prim.NodePath, []int{0}) {
		t.Errorf("NodePath = %v, want [0]", prim.NodePath)
	}
	if !reflect.DeepEqual(prim.Indices, []uint32{0, 1, 2}) {
		t.Errorf("Indices = %v, want [0 1 2]", prim.Indices)
	}
}

func TestReadZUpScene_ParentRotationAndTwoInstances(t *testing.T) {
	const (
		root  = 0
		child = 1
		other = 2
	)
	doc := newIndexedTriangleDoc()
	doc.Nodes = []*gltf.Node{
		// Rotate +90 degrees about glTF Z, then place the child.
		{Rotation: [4]float64{0, 0, sqrtHalf, sqrtHalf}, Children: []int{child}},
		{Mesh: gltf.Index(0), Translation: [3]float64{1, 0, 0}},
		// Same mesh, second instance: identity rotation, own translation.
		{Mesh: gltf.Index(0), Translation: [3]float64{0, 0, 2}},
	}
	singleScene(doc, root, other)
	// Snapshot the document through the JSON encoder, which walks every
	// field (including the node structs) rather than sharing pointers.
	before, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	bufferBefore := append([]byte(nil), doc.Buffers[0].Data...)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Primitives) != 2 {
		t.Fatalf("got %d primitives, want 2", len(got.Primitives))
	}

	// First instance: parent rotation Rz(90) * translation (1, 0, 0).
	// glTF vertices: (0,0,0) -> (0,1,0); (1,0,0) -> (0,2,0); (0,1,0) -> (-1,1,0).
	// Z-up: (x, -z, y).
	first := got.Primitives[0]
	if first.NodeIndex != child || first.MeshIndex != 0 || first.PrimitiveIndex != 0 {
		t.Errorf("first attribution = node %d mesh %d primitive %d, want %d/0/0",
			first.NodeIndex, first.MeshIndex, first.PrimitiveIndex, child)
	}
	if !reflect.DeepEqual(first.NodePath, []int{root, child}) {
		t.Errorf("first NodePath = %v, want [%d %d]", first.NodePath, root, child)
	}
	assertVec3(t, "first Positions[0]", first.Positions[0], [3]float32{0, 0, 1})
	assertVec3(t, "first Positions[1]", first.Positions[1], [3]float32{0, 0, 2})
	assertVec3(t, "first Positions[2]", first.Positions[2], [3]float32{-1, 0, 1})
	// Normals are rotated too: +Y -> -X in glTF, -> -X in Z-up.
	assertVec3(t, "first Normals[0]", first.Normals[0], [3]float32{-1, 0, 0})

	// Second instance: same mesh, translation (0, 0, 2), no rotation.
	second := got.Primitives[1]
	if second.NodeIndex != other || second.MeshIndex != 0 || second.PrimitiveIndex != 0 {
		t.Errorf("second attribution = node %d mesh %d primitive %d, want %d/0/0",
			second.NodeIndex, second.MeshIndex, second.PrimitiveIndex, other)
	}
	if !reflect.DeepEqual(second.NodePath, []int{other}) {
		t.Errorf("second NodePath = %v, want [%d]", second.NodePath, other)
	}
	assertVec3(t, "second Positions[0]", second.Positions[0], [3]float32{0, -2, 0})
	assertVec3(t, "second Positions[2]", second.Positions[2], [3]float32{0, -2, 1})
	assertVec3(t, "second Normals[0]", second.Normals[0], [3]float32{0, 0, 1})

	// The two instances must not alias each other's buffers.
	second.Positions[0] = [3]float32{99, 99, 99}
	assertVec3(t, "first Positions[0] after mutating second", first.Positions[0], [3]float32{0, 0, 1})

	// The source document is left untouched.
	after, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Error("document was modified by ReadZUpScene")
	}
	if !reflect.DeepEqual(doc.Buffers[0].Data, bufferBefore) {
		t.Error("buffer data was modified")
	}
}

func TestReadZUpScene_NonUniformScaleNormals(t *testing.T) {
	doc := gltf.NewDocument()
	pos := modeler.WritePosition(doc, [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}})
	norm := modeler.WriteNormal(doc, [][3]float32{{1, 1, 1}, {1, 1, 1}, {1, 1, 1}})
	idx := modeler.WriteIndices(doc, []uint16{0, 1, 2})
	doc.Meshes = []*gltf.Mesh{{Primitives: []*gltf.Primitive{{
		Attributes: gltf.PrimitiveAttributes{gltf.POSITION: pos, gltf.NORMAL: norm},
		Indices:    gltf.Index(idx),
	}}}}
	doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0), Scale: [3]float64{1, 2, 3}}}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Primitives[0]
	assertVec3(t, "Positions[2]", p.Positions[2], [3]float32{0, 0, 2})

	// Inverse-transpose of diag(1,2,3) is diag(1, 1/2, 1/3), so the
	// normal direction is (1, 0.5, 1/3), then mapped to Z-up:
	// (1, -1/3, 1/2) and normalised.
	want := [3]float32{1, -1.0 / 3.0, 0.5}
	l := math.Sqrt(float64(want[0]*want[0] + want[1]*want[1] + want[2]*want[2]))
	for i := range want {
		want[i] /= float32(l)
	}
	for i, n := range p.Normals {
		assertVec3(t, "Normals", n, want)
		if got := math.Sqrt(float64(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])); math.Abs(got-1) > 1e-6 {
			t.Errorf("normal %d length = %v, want 1", i, got)
		}
	}
	// Non-uniform positive scaling must not be reported as mirrored.
	if p.Mirrored {
		t.Error("Mirrored = true for a positive scale")
	}
}

func TestReadZUpScene_NegativeScaleMirrors(t *testing.T) {
	doc := newIndexedTriangleDoc()
	doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0), Scale: [3]float64{-1, 1, 1}}}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Primitives[0]
	if !p.Mirrored {
		t.Fatal("Mirrored = false for a negative scale")
	}
	// Reflecting X flips the vertices but must not flip the surface:
	// the triangle winding is reversed to compensate.
	assertVec3(t, "Positions[1]", p.Positions[1], [3]float32{-1, 0, 0})
	if !reflect.DeepEqual(p.Indices, []uint32{0, 2, 1}) {
		t.Errorf("Indices = %v, want [0 2 1]", p.Indices)
	}
	// Normal (0, 1, 0) stays +Z under a negative X scale.
	assertVec3(t, "Normals[0]", p.Normals[0], [3]float32{0, 0, 1})
}

func TestReadZUpScene_MissingNormalsAndNonIndexed(t *testing.T) {
	doc := gltf.NewDocument()
	pos := modeler.WritePosition(doc, [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}})
	doc.Meshes = []*gltf.Mesh{{Primitives: []*gltf.Primitive{{
		Attributes: gltf.PrimitiveAttributes{gltf.POSITION: pos},
	}}}}
	doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0)}}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Primitives[0]
	if p.HasNormals() || p.Normals != nil {
		t.Errorf("Normals = %v, want nil when NORMAL is absent", p.Normals)
	}
	if !reflect.DeepEqual(p.Indices, []uint32{0, 1, 2}) {
		t.Errorf("Indices = %v, want sequential [0 1 2]", p.Indices)
	}
}

func TestReadZUpScene_SkipsNonTriangles(t *testing.T) {
	doc := newIndexedTriangleDoc()
	pos := doc.Meshes[0].Primitives[0].Attributes[gltf.POSITION]
	doc.Meshes[0].Primitives = append(doc.Meshes[0].Primitives, &gltf.Primitive{
		Attributes: gltf.PrimitiveAttributes{gltf.POSITION: pos},
		Mode:       gltf.PrimitiveLines,
	})
	doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0)}}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Primitives) != 1 {
		t.Fatalf("got %d primitives, want 1", len(got.Primitives))
	}
	want := []modeler.ZUpSkippedPrimitive{{
		NodeIndex: 0, MeshIndex: 0, PrimitiveIndex: 1, Mode: gltf.PrimitiveLines,
	}}
	if !reflect.DeepEqual(got.Skipped, want) {
		t.Errorf("Skipped = %v, want %v", got.Skipped, want)
	}
}

func TestReadZUpScene_Errors(t *testing.T) {
	base := func() *gltf.Document {
		doc := newIndexedTriangleDoc()
		doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0)}}
		singleScene(doc, 0)
		return doc
	}
	tests := []struct {
		name string
		mod  func(*gltf.Document)
	}{
		{"nil-document", func(doc *gltf.Document) {}},
		{"scene-out-of-range", func(doc *gltf.Document) { doc.Scenes = nil }},
		{"nil-scene", func(doc *gltf.Document) { doc.Scenes[0] = nil }},
		{"root-node-out-of-range", func(doc *gltf.Document) { doc.Scenes[0].Nodes = []int{5} }},
		{"nil-node", func(doc *gltf.Document) { doc.Nodes[0] = nil }},
		{"mesh-out-of-range", func(doc *gltf.Document) { doc.Nodes[0].Mesh = gltf.Index(3) }},
		{"nil-mesh", func(doc *gltf.Document) { doc.Meshes[0] = nil }},
		{"nil-primitive", func(doc *gltf.Document) {
			doc.Meshes[0].Primitives = append(doc.Meshes[0].Primitives, nil)
		}},
		{"missing-position", func(doc *gltf.Document) {
			delete(doc.Meshes[0].Primitives[0].Attributes, gltf.POSITION)
		}},
		{"position-accessor-out-of-range", func(doc *gltf.Document) {
			doc.Meshes[0].Primitives[0].Attributes[gltf.POSITION] = 42
		}},
		{"normal-count-mismatch", func(doc *gltf.Document) {
			doc.Accessors[doc.Meshes[0].Primitives[0].Attributes[gltf.NORMAL]].Count = 2
		}},
		{"index-out-of-range", func(doc *gltf.Document) {
			modeler.WriteIndices(doc, []uint16{0, 1, 3})
			doc.Meshes[0].Primitives[0].Indices = gltf.Index(len(doc.Accessors) - 1)
		}},
		{"index-missing", func(doc *gltf.Document) {
			doc.Meshes[0].Primitives[0].Indices = gltf.Index(99)
		}},
		{"index-count-not-triangles", func(doc *gltf.Document) {
			modeler.WriteIndices(doc, []uint16{0, 1})
			doc.Meshes[0].Primitives[0].Indices = gltf.Index(len(doc.Accessors) - 1)
		}},
		{"non-indexed-not-multiple-of-three", func(doc *gltf.Document) {
			doc.Meshes[0].Primitives[0].Indices = nil
			doc.Accessors[doc.Meshes[0].Primitives[0].Attributes[gltf.POSITION]].Count = 2
		}},
		{"node-cycle", func(doc *gltf.Document) {
			doc.Nodes[0].Children = []int{0}
		}},
		{"node-shared-by-two-parents", func(doc *gltf.Document) {
			doc.Nodes = append(doc.Nodes, &gltf.Node{Children: []int{0}})
			doc.Scenes[0].Nodes = []int{0, 1}
		}},
		{"node-child-out-of-range", func(doc *gltf.Document) {
			doc.Nodes[0].Children = []int{7}
		}},
		{"matrix-and-trs", func(doc *gltf.Document) {
			m := gltf.DefaultMatrix
			m[12] = 3 // a non-identity matrix plus a translation
			doc.Nodes[0].Matrix = m
			doc.Nodes[0].Translation = [3]float64{1, 0, 0}
		}},
		{"non-affine-matrix", func(doc *gltf.Document) {
			m := gltf.DefaultMatrix
			m[3] = 1 // m[3] is part of the bottom row in column-major order.
			doc.Nodes[0].Matrix = m
		}},
		{"non-finite-translation", func(doc *gltf.Document) {
			doc.Nodes[0].Translation = [3]float64{0, math.Inf(1), 0}
		}},
		{"zero-normal", func(doc *gltf.Document) {
			modeler.WriteNormal(doc, [][3]float32{{0, 0, 0}, {0, 1, 0}, {0, 1, 0}})
			doc.Meshes[0].Primitives[0].Attributes[gltf.NORMAL] = len(doc.Accessors) - 1
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := base()
			tt.mod(doc)
			scene := 0
			if tt.name == "nil-document" {
				doc = nil
			}
			if tt.name == "scene-out-of-range" {
				scene = 3
			}
			if _, err := modeler.ReadZUpScene(doc, scene); err == nil {
				t.Error("ReadZUpScene() error = nil, want an error")
			}
		})
	}
}

func TestReadZUpScene_RejectsDynamicGeometry(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*gltf.Document)
	}{
		{"skinned-node", func(doc *gltf.Document) {
			doc.Nodes[0].Skin = gltf.Index(0)
		}},
		{"animated-node", func(doc *gltf.Document) {
			doc.Nodes[0].Name = "animated"
			doc.Animations = []*gltf.Animation{{
				Channels: []*gltf.AnimationChannel{{
					Target: gltf.AnimationChannelTarget{
						Node: gltf.Index(0),
						Path: gltf.TRSTranslation,
					},
				}},
			}}
		}},
		{"morph-targets", func(doc *gltf.Document) {
			doc.Meshes[0].Primitives[0].Targets = []gltf.PrimitiveAttributes{{gltf.POSITION: 0}}
		}},
		{"skinning-attributes", func(doc *gltf.Document) {
			doc.Meshes[0].Primitives[0].Attributes[gltf.JOINTS_0] = 0
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := newIndexedTriangleDoc()
			doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0)}}
			singleScene(doc, 0)
			tt.mod(doc)
			_, err := modeler.ReadZUpScene(doc, 0)
			if !errors.Is(err, modeler.ErrZUpUnsupported) {
				t.Fatalf("error = %v, want ErrZUpUnsupported", err)
			}
		})
	}
}

func TestReadZUpScene_DeepHierarchy(t *testing.T) {
	doc := newIndexedTriangleDoc()
	// Root -> translate(0,0,1) -> translate(0,0,1) -> mesh.
	doc.Nodes = []*gltf.Node{
		{Children: []int{1}},
		{Translation: [3]float64{0, 0, 1}, Children: []int{2}},
		{Translation: [3]float64{0, 0, 1}, Mesh: gltf.Index(0)},
	}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Primitives) != 1 {
		t.Fatalf("got %d primitives, want 1", len(got.Primitives))
	}
	p := got.Primitives[0]
	// Both translations are +Z in glTF, which is -Y in Z-up.
	assertVec3(t, "Positions[0]", p.Positions[0], [3]float32{0, -2, 0})
	assertVec3(t, "Positions[2]", p.Positions[2], [3]float32{0, -2, 1})
	if !reflect.DeepEqual(p.NodePath, []int{0, 1, 2}) {
		t.Errorf("NodePath = %v, want [0 1 2]", p.NodePath)
	}
}

func TestReadZUpScene_SingularTransformWithoutNormals(t *testing.T) {
	doc := gltf.NewDocument()
	pos := modeler.WritePosition(doc, [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}})
	idx := modeler.WriteIndices(doc, []uint16{0, 1, 2})
	doc.Meshes = []*gltf.Mesh{{Primitives: []*gltf.Primitive{{
		Attributes: gltf.PrimitiveAttributes{gltf.POSITION: pos},
		Indices:    gltf.Index(idx),
	}}}}
	doc.Nodes = []*gltf.Node{{Mesh: gltf.Index(0), Scale: [3]float64{1, 0, 1}}}
	singleScene(doc, 0)

	if _, err := modeler.ReadZUpScene(doc, 0); err == nil {
		t.Fatal("ReadZUpScene() error = nil for a singular transform without normals")
	}
}

func TestReadZUpScene_MatrixTransform(t *testing.T) {
	doc := newIndexedTriangleDoc()
	// Column-major matrix for translate(0, 0, 2).
	doc.Nodes = []*gltf.Node{{
		Matrix: [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 2, 1},
		Mesh:   gltf.Index(0),
	}}
	singleScene(doc, 0)

	got, err := modeler.ReadZUpScene(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Primitives[0]
	assertVec3(t, "Positions[0]", p.Positions[0], [3]float32{0, -2, 0})
	assertVec3(t, "Positions[2]", p.Positions[2], [3]float32{0, -2, 1})
}
