package modeler

import (
	"errors"
	"fmt"
	"math"

	"github.com/qmuntal/gltf"
)

// ErrZUpUnsupported reports scene geometry that cannot be represented
// statically in the Z-up view. The Z-up view has no runtime state, so
// skinned meshes, nodes targeted by an animation and morph targets are
// rejected instead of being expanded as if they were static geometry.
// Use errors.Is to test for it.
var ErrZUpUnsupported = errors.New("gltf: z-up scene view does not support dynamic geometry")

// YUpToZUp maps a vector from glTF's Y-up convention to a Z-up convention:
//
//	(x, y, z) -> (x, -z, y)
//
// so glTF's (0, 1, 0) becomes (0, 0, 1). The mapping is a rotation with
// determinant +1, so it preserves handedness, triangle winding and vector
// lengths. It is applied to both positions and normals by ReadZUpScene.
func YUpToZUp(v [3]float64) [3]float64 {
	return [3]float64{v[0], -v[2], v[1]}
}

// ZUpSkippedPrimitive records a mesh primitive that was not expanded by
// ReadZUpScene because its mode is not TRIANGLES. The Z-up view does not
// silently drop geometry: every non-triangle primitive is reported here.
type ZUpSkippedPrimitive struct {
	NodeIndex      int
	MeshIndex      int
	PrimitiveIndex int
	Mode           gltf.PrimitiveMode
}

// ZUpPrimitive is one TRIANGLES primitive instance of a mesh in a scene,
// with its geometry expressed in Z-up engine coordinates.
//
// A mesh referenced by several nodes produces one ZUpPrimitive per node,
// each with its own world-transformed vertex data. Positions and normals
// are freshly allocated copies; the source document is not aliased and is
// never modified.
type ZUpPrimitive struct {
	// NodeIndex, MeshIndex and PrimitiveIndex identify the source of the
	// instance in the original document.
	NodeIndex      int
	MeshIndex      int
	PrimitiveIndex int
	// NodePath lists the node indices from the scene root down to the
	// instancing node, both inclusive. It identifies which occurrence of
	// a reused mesh this instance represents.
	NodePath []int
	// Material is a copy of the source primitive material index, or nil.
	Material *int

	// Positions holds one entry per source vertex, transformed by the
	// node's world matrix and converted to Z-up engine coordinates.
	Positions [][3]float32
	// Normals holds unit normals in engine coordinates, one per position,
	// or nil if the source primitive has no NORMAL attribute. Normals are
	// transformed with the inverse-transpose of the world matrix, so they
	// stay perpendicular to the surface under non-uniform and negative
	// scaling.
	Normals [][3]float32
	// Indices is the triangle index list, three indices per triangle. If
	// the source primitive is non-indexed, sequential indices are
	// generated. When Mirrored is true the winding of each triangle is
	// reversed so that its front face keeps facing the same way.
	Indices []uint32
	// Mirrored reports that the world transform has a negative
	// determinant. In that case triangle winding has been reversed to
	// compensate for the reflection.
	Mirrored bool
}

// HasNormals reports whether Normals was populated from a NORMAL
// attribute. It is false when the source primitive has no normals; in that
// case callers that need lighting must derive geometric normals
// themselves.
func (p *ZUpPrimitive) HasNormals() bool {
	return p.Normals != nil
}

// ZUpScene is a read-only, Z-up view of the static triangle geometry of a
// glTF scene. It is produced by ReadZUpScene.
type ZUpScene struct {
	// Scene is the index of the source scene and Name its name.
	Scene int
	Name  string
	// RootNodes is a copy of the scene's root node indices.
	RootNodes []int
	// Primitives holds one instance per triangle primitive reachable from
	// a mesh node, in depth-first hierarchy order.
	Primitives []ZUpPrimitive
	// Skipped lists the reachable primitives that use a non-TRIANGLES
	// mode and therefore are not part of Primitives.
	Skipped []ZUpSkippedPrimitive
}

// ReadZUpScene returns a read-only, Z-up view of the static triangle
// geometry instanced by the given scene.
//
// glTF stores geometry in a right-handed, Y-up coordinate system, while
// many game engines use a right-handed, Z-up system. Mapping only node
// translations would leave rotations, normals and every instance of a
// reused mesh in the wrong orientation. ReadZUpScene therefore resolves
// each node's world transform from either its matrix or its TRS
// properties, applies it to the mesh vertices, and then converts the
// result with YUpToZUp, so a glTF (0, 1, 0) vector becomes (0, 0, 1).
//
// Each reachable TRIANGLES primitive of each mesh node produces one
// ZUpPrimitive. A mesh instantiated by two nodes appears twice with the
// same MeshIndex but different NodeIndex, NodePath and transformed vertex
// data. Primitives with another mode are listed in ZUpScene.Skipped.
//
// The following input is rejected with an error instead of returning
// plausible but wrong geometry:
//
//   - scene or node indices out of range, nil scenes/nodes/meshes/
//     primitives and accessors;
//   - node hierarchies that are not disjoint trees (cycles or a node
//     reached from more than one parent), as glTF requires;
//   - nodes that define both a matrix and TRS properties, or a matrix
//     that is not affine or contains non-finite values;
//   - primitives without a POSITION attribute, with mismatched
//     POSITION/NORMAL counts, with a TRIANGLES index count that is not a
//     multiple of three, or with indices outside the vertex range;
//   - singular world transforms (e.g. a zero scale), which collapse the
//     geometry and make its winding undefined;
//   - zero-length normals and non-finite transformed values.
//
// Dynamic geometry is rejected with ErrZUpUnsupported: skinned nodes,
// nodes targeted by any animation channel, primitives with skinning
// attributes, and primitives with morph targets.
//
// ReadZUpScene never modifies doc or its buffers.
func ReadZUpScene(doc *gltf.Document, scene int) (*ZUpScene, error) {
	if doc == nil {
		return nil, errors.New("gltf: document is nil")
	}
	if scene < 0 || scene >= len(doc.Scenes) {
		return nil, fmt.Errorf("gltf: scene index %d out of range", scene)
	}
	src := doc.Scenes[scene]
	if src == nil {
		return nil, fmt.Errorf("gltf: scene %d is nil", scene)
	}
	out := &ZUpScene{
		Scene:     scene,
		Name:      src.Name,
		RootNodes: append([]int(nil), src.Nodes...),
	}
	r := &zupReader{
		doc:      doc,
		out:      out,
		state:    make(map[int]uint8, len(doc.Nodes)),
		animated: zupAnimatedNodes(doc),
	}

	// Process roots in scene order, fully expanding each root's subtree
	// before the next root. Frames on the stack form the current path,
	// which makes cycle detection cheap.
	stack := make([]zupFrame, 0, 8)
	for _, root := range src.Nodes {
		var err error
		stack, err = r.push(stack, root, zupIdentity, nil)
		if err != nil {
			return nil, err
		}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			node := doc.Nodes[f.node]
			if f.child < len(node.Children) {
				child := node.Children[f.child]
				f.child++
				stack, err = r.push(stack, child, f.world, f.path)
				if err != nil {
					return nil, err
				}
				continue
			}
			r.state[f.node] = zupStateDone
			stack = stack[:len(stack)-1]
		}
	}
	return out, nil
}

const (
	zupStateActive uint8 = 1
	zupStateDone   uint8 = 2
)

type zupFrame struct {
	node  int
	world zupAffine
	path  []int
	child int
}

type zupReader struct {
	doc      *gltf.Document
	out      *ZUpScene
	state    map[int]uint8
	animated map[int]bool
}

func (r *zupReader) push(stack []zupFrame, index int, parent zupAffine, parentPath []int) ([]zupFrame, error) {
	if index < 0 || index >= len(r.doc.Nodes) {
		return stack, fmt.Errorf("gltf: node index %d out of range", index)
	}
	node := r.doc.Nodes[index]
	if node == nil {
		return stack, fmt.Errorf("gltf: node %d is nil", index)
	}
	switch r.state[index] {
	case zupStateActive:
		return stack, fmt.Errorf("gltf: node %d appears more than once in the scene hierarchy (cycle or shared node)", index)
	case zupStateDone:
		return stack, fmt.Errorf("gltf: node %d is referenced by more than one parent", index)
	}
	if node.Skin != nil {
		return stack, fmt.Errorf("%w: node %d is skinned", ErrZUpUnsupported, index)
	}
	if r.animated[index] {
		return stack, fmt.Errorf("%w: node %d is targeted by an animation", ErrZUpUnsupported, index)
	}
	local, err := zupLocalTransform(node)
	if err != nil {
		return stack, fmt.Errorf("gltf: node %d: %w", index, err)
	}
	world := parent.mul(local)
	path := make([]int, len(parentPath)+1)
	copy(path, parentPath)
	path[len(parentPath)] = index
	r.state[index] = zupStateActive
	if node.Mesh != nil {
		if err := r.addMesh(index, *node.Mesh, world, path); err != nil {
			return stack, err
		}
	}
	return append(stack, zupFrame{node: index, world: world, path: path}), nil
}

func (r *zupReader) addMesh(nodeIndex, meshIndex int, world zupAffine, path []int) error {
	if meshIndex < 0 || meshIndex >= len(r.doc.Meshes) {
		return fmt.Errorf("gltf: node %d: mesh index %d out of range", nodeIndex, meshIndex)
	}
	mesh := r.doc.Meshes[meshIndex]
	if mesh == nil {
		return fmt.Errorf("gltf: node %d: mesh %d is nil", nodeIndex, meshIndex)
	}
	for i, prim := range mesh.Primitives {
		if prim == nil {
			return fmt.Errorf("gltf: mesh %d: primitive %d is nil", meshIndex, i)
		}
		if prim.Mode != gltf.PrimitiveTriangles {
			r.out.Skipped = append(r.out.Skipped, ZUpSkippedPrimitive{
				NodeIndex:      nodeIndex,
				MeshIndex:      meshIndex,
				PrimitiveIndex: i,
				Mode:           prim.Mode,
			})
			continue
		}
		ctx := fmt.Sprintf("node %d mesh %d primitive %d", nodeIndex, meshIndex, i)
		if len(prim.Targets) > 0 {
			return fmt.Errorf("%w: %s has morph targets", ErrZUpUnsupported, ctx)
		}
		if _, ok := prim.Attributes[gltf.JOINTS_0]; ok {
			return fmt.Errorf("%w: %s has skinning attributes", ErrZUpUnsupported, ctx)
		}
		if _, ok := prim.Attributes[gltf.WEIGHTS_0]; ok {
			return fmt.Errorf("%w: %s has skinning attributes", ErrZUpUnsupported, ctx)
		}
		zp, err := r.readPrimitive(ctx, prim, world, path)
		if err != nil {
			return err
		}
		zp.NodeIndex = nodeIndex
		zp.MeshIndex = meshIndex
		zp.PrimitiveIndex = i
		r.out.Primitives = append(r.out.Primitives, zp)
	}
	return nil
}

func (r *zupReader) readPrimitive(ctx string, prim *gltf.Primitive, world zupAffine, path []int) (ZUpPrimitive, error) {
	var zp ZUpPrimitive
	posIndex, ok := prim.Attributes[gltf.POSITION]
	if !ok {
		return zp, fmt.Errorf("gltf: %s has no POSITION attribute", ctx)
	}
	posAcr, err := zupAccessor(r.doc, posIndex, "POSITION")
	if err != nil {
		return zp, fmt.Errorf("gltf: %s: %w", ctx, err)
	}
	positions, err := ReadPosition(r.doc, posAcr, nil)
	if err != nil {
		return zp, fmt.Errorf("gltf: %s: reading POSITION: %w", ctx, err)
	}
	if len(positions) == 0 {
		return zp, fmt.Errorf("gltf: %s has no vertices", ctx)
	}

	var normals [][3]float32
	if normalIndex, ok := prim.Attributes[gltf.NORMAL]; ok {
		normalAcr, err := zupAccessor(r.doc, normalIndex, "NORMAL")
		if err != nil {
			return zp, fmt.Errorf("gltf: %s: %w", ctx, err)
		}
		normals, err = ReadNormal(r.doc, normalAcr, nil)
		if err != nil {
			return zp, fmt.Errorf("gltf: %s: reading NORMAL: %w", ctx, err)
		}
		if len(normals) != len(positions) {
			return zp, fmt.Errorf("gltf: %s has %d normals for %d positions", ctx, len(normals), len(positions))
		}
	}

	indices, err := zupIndices(r.doc, ctx, prim, len(positions))
	if err != nil {
		return zp, err
	}

	zp.Positions = make([][3]float32, len(positions))
	for i, p := range positions {
		v := world.apply([3]float64{float64(p[0]), float64(p[1]), float64(p[2])})
		v = YUpToZUp(v)
		out := [3]float32{float32(v[0]), float32(v[1]), float32(v[2])}
		if !zupFinite3(v) || !zupFinite3f(out) {
			return zp, fmt.Errorf("gltf: %s: vertex %d transforms to a non-finite value", ctx, i)
		}
		zp.Positions[i] = out
	}

	det := world.det()
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return zp, fmt.Errorf("gltf: %s has a singular or non-finite world transform", ctx)
	}
	if normals != nil {
		inv, ok := world.inverseTranspose()
		if !ok {
			return zp, fmt.Errorf("gltf: %s has a singular world transform, cannot transform normals", ctx)
		}
		zp.Normals = make([][3]float32, len(normals))
		for i, n := range normals {
			v := zupMatVec(inv, [3]float64{float64(n[0]), float64(n[1]), float64(n[2])})
			v = YUpToZUp(v)
			l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
			out := [3]float32{float32(v[0] / l), float32(v[1] / l), float32(v[2] / l)}
			if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) || !zupFinite3f(out) {
				return zp, fmt.Errorf("gltf: %s: normal %d cannot be normalised", ctx, i)
			}
			zp.Normals[i] = out
		}
	}

	zp.Mirrored = det < 0
	zp.Indices = indices
	if zp.Mirrored {
		for i := 0; i+2 < len(zp.Indices); i += 3 {
			zp.Indices[i+1], zp.Indices[i+2] = zp.Indices[i+2], zp.Indices[i+1]
		}
	}
	if prim.Material != nil {
		material := *prim.Material
		zp.Material = &material
	}
	zp.NodePath = append([]int(nil), path...)
	return zp, nil
}

func zupIndices(doc *gltf.Document, ctx string, prim *gltf.Primitive, vertexCount int) ([]uint32, error) {
	if prim.Indices == nil {
		if vertexCount%3 != 0 {
			return nil, fmt.Errorf("gltf: %s: non-indexed TRIANGLES primitive has %d vertices, not a multiple of 3", ctx, vertexCount)
		}
		if uint64(vertexCount) > uint64(^uint32(0)) {
			return nil, fmt.Errorf("gltf: %s has too many vertices", ctx)
		}
		indices := make([]uint32, vertexCount)
		for i := range indices {
			indices[i] = uint32(i)
		}
		return indices, nil
	}
	acr, err := zupAccessor(doc, *prim.Indices, "indices")
	if err != nil {
		return nil, fmt.Errorf("gltf: %s: %w", ctx, err)
	}
	indices, err := ReadIndices(doc, acr, nil)
	if err != nil {
		return nil, fmt.Errorf("gltf: %s: reading indices: %w", ctx, err)
	}
	if len(indices)%3 != 0 {
		return nil, fmt.Errorf("gltf: %s has %d indices, not a multiple of 3", ctx, len(indices))
	}
	for i, index := range indices {
		if uint64(index) >= uint64(vertexCount) {
			return nil, fmt.Errorf("gltf: %s: index %d at position %d out of range [0, %d)", ctx, index, i, vertexCount)
		}
	}
	return indices, nil
}

func zupAccessor(doc *gltf.Document, index int, what string) (*gltf.Accessor, error) {
	if index < 0 || index >= len(doc.Accessors) {
		return nil, fmt.Errorf("gltf: %s accessor index %d out of range", what, index)
	}
	acr := doc.Accessors[index]
	if acr == nil {
		return nil, fmt.Errorf("gltf: %s accessor %d is nil", what, index)
	}
	return acr, nil
}

func zupAnimatedNodes(doc *gltf.Document) map[int]bool {
	animated := make(map[int]bool)
	for _, anim := range doc.Animations {
		if anim == nil {
			continue
		}
		for _, channel := range anim.Channels {
			if channel == nil || channel.Target.Node == nil {
				continue
			}
			animated[*channel.Target.Node] = true
		}
	}
	return animated
}

// zupAffine is an affine transform. m is the 3x3 linear part in row-major
// order, m[row][col], and t is the translation.
type zupAffine struct {
	m [3][3]float64
	t [3]float64
}

var zupIdentity = zupAffine{
	m: [3][3]float64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
}

func (a zupAffine) apply(p [3]float64) [3]float64 {
	return [3]float64{
		a.m[0][0]*p[0] + a.m[0][1]*p[1] + a.m[0][2]*p[2] + a.t[0],
		a.m[1][0]*p[0] + a.m[1][1]*p[1] + a.m[1][2]*p[2] + a.t[1],
		a.m[2][0]*p[0] + a.m[2][1]*p[1] + a.m[2][2]*p[2] + a.t[2],
	}
}

// mul returns a*b, i.e. apply b first and then a.
func (a zupAffine) mul(b zupAffine) zupAffine {
	var r zupAffine
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r.m[i][j] = a.m[i][0]*b.m[0][j] + a.m[i][1]*b.m[1][j] + a.m[i][2]*b.m[2][j]
		}
		r.t[i] = a.m[i][0]*b.t[0] + a.m[i][1]*b.t[1] + a.m[i][2]*b.t[2] + a.t[i]
	}
	return r
}

func (a zupAffine) det() float64 {
	return a.m[0][0]*(a.m[1][1]*a.m[2][2]-a.m[1][2]*a.m[2][1]) -
		a.m[0][1]*(a.m[1][0]*a.m[2][2]-a.m[1][2]*a.m[2][0]) +
		a.m[0][2]*(a.m[1][0]*a.m[2][1]-a.m[1][1]*a.m[2][0])
}

// inverseTranspose returns the matrix that transforms normals: the
// transpose of the inverse of the linear part. It fails for singular
// transforms.
func (a zupAffine) inverseTranspose() ([3][3]float64, bool) {
	var n [3][3]float64
	d := a.det()
	if d == 0 || math.IsNaN(d) || math.IsInf(d, 0) {
		return n, false
	}
	// (A^-1)^T[i][j] equals cofactor(i, j) / det(A).
	n[0][0] = (a.m[1][1]*a.m[2][2] - a.m[1][2]*a.m[2][1]) / d
	n[0][1] = -(a.m[1][0]*a.m[2][2] - a.m[1][2]*a.m[2][0]) / d
	n[0][2] = (a.m[1][0]*a.m[2][1] - a.m[1][1]*a.m[2][0]) / d
	n[1][0] = -(a.m[0][1]*a.m[2][2] - a.m[0][2]*a.m[2][1]) / d
	n[1][1] = (a.m[0][0]*a.m[2][2] - a.m[0][2]*a.m[2][0]) / d
	n[1][2] = -(a.m[0][0]*a.m[2][1] - a.m[0][1]*a.m[2][0]) / d
	n[2][0] = (a.m[0][1]*a.m[1][2] - a.m[0][2]*a.m[1][1]) / d
	n[2][1] = -(a.m[0][0]*a.m[1][2] - a.m[0][2]*a.m[1][0]) / d
	n[2][2] = (a.m[0][0]*a.m[1][1] - a.m[0][1]*a.m[1][0]) / d
	for _, row := range n {
		for _, v := range row {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return n, false
			}
		}
	}
	return n, true
}

func zupMatVec(m [3][3]float64, v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

func zupFinite3(v [3]float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

func zupFinite3f(v [3]float32) bool {
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
	}
	return true
}

// zupLocalTransform resolves a node's local matrix from either its matrix
// or its TRS properties, following the same precedence as the encoder.
func zupLocalTransform(node *gltf.Node) (zupAffine, error) {
	hasMatrix := node.Matrix != gltf.DefaultMatrix && node.Matrix != [16]float64{}
	hasRotation := node.Rotation != gltf.DefaultRotation && node.Rotation != [4]float64{}
	hasScale := node.Scale != gltf.DefaultScale && node.Scale != [3]float64{}
	hasTranslation := node.Translation != [3]float64{}
	if hasMatrix && (hasRotation || hasScale || hasTranslation) {
		return zupAffine{}, errors.New("defines both a matrix and TRS properties")
	}
	if hasMatrix {
		return zupAffineFromMatrix(node.Matrix)
	}

	quat := gltf.DefaultRotation
	if hasRotation {
		quat = node.Rotation
	}
	scale := gltf.DefaultScale
	if hasScale {
		scale = node.Scale
	}
	translation := node.Translation
	for _, v := range quat {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return zupAffine{}, errors.New("has a non-finite rotation")
		}
	}
	for _, v := range scale {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return zupAffine{}, errors.New("has a non-finite scale")
		}
	}
	for _, v := range translation {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return zupAffine{}, errors.New("has a non-finite translation")
		}
	}
	// glTF requires a unit quaternion; normalise defensively so the
	// rotation below is a pure rotation.
	norm := math.Sqrt(quat[0]*quat[0] + quat[1]*quat[1] + quat[2]*quat[2] + quat[3]*quat[3])
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return zupAffine{}, errors.New("has an invalid rotation")
	}
	x, y, z, w := quat[0]/norm, quat[1]/norm, quat[2]/norm, quat[3]/norm
	rotation := [3][3]float64{
		{1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w)},
		{2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w)},
		{2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y)},
	}
	var a zupAffine
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			a.m[i][j] = rotation[i][j] * scale[j]
		}
	}
	a.t = translation
	return a, nil
}

// zupAffineFromMatrix converts a column-major glTF 4x4 matrix into an
// affine transform, rejecting non-affine and non-finite matrices.
func zupAffineFromMatrix(m [16]float64) (zupAffine, error) {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return zupAffine{}, errors.New("has a non-finite matrix")
		}
	}
	if m[3] != 0 || m[7] != 0 || m[11] != 0 || m[15] != 1 {
		return zupAffine{}, errors.New("has a non-affine matrix")
	}
	var a zupAffine
	for col := 0; col < 3; col++ {
		for row := 0; row < 3; row++ {
			a.m[row][col] = m[col*4+row]
		}
	}
	a.t = [3]float64{m[12], m[13], m[14]}
	return a, nil
}
