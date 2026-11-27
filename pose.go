package gltf

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// Errors returned by [BlendPoses].
var (
	// ErrNilDocument is returned when the document is nil.
	ErrNilDocument = errors.New("gltf: nil document")
	// ErrWeightOutOfRange is returned when the blend weight is NaN or is
	// outside the [0, 1] interval.
	ErrWeightOutOfRange = errors.New("gltf: pose blend weight out of range")
	// ErrNodeIndexOutOfRange is returned when a pose references a node index
	// that does not exist in the document.
	ErrNodeIndexOutOfRange = errors.New("gltf: pose node index out of range")
	// ErrMatrixTRSConflict is returned when a blended node defines a matrix.
	// A matrix transform cannot be represented as TRS, and the glTF
	// specification forbids nodes from defining both a matrix and TRS
	// properties.
	ErrMatrixTRSConflict = errors.New("gltf: node matrix conflicts with TRS pose")
	// ErrInvalidPose is returned when a pose or node transform contains
	// non-finite values or a quaternion that cannot be normalized.
	ErrInvalidPose = errors.New("gltf: invalid pose value")
	// ErrHierarchyCycle is returned when the node hierarchy contains a cycle
	// while computing world transforms.
	ErrHierarchyCycle = errors.New("gltf: node hierarchy cycle")
)

// NodePose is a partial local transform of a node expressed as translation,
// rotation and scale (TRS).
//
// A nil component is absent from the pose and, when blended, falls back to the
// corresponding value of the node in the document. This makes it possible to
// sample only the TRS properties that an animation channel actually targets.
type NodePose struct {
	Translation *[3]float64 // Translation, or nil if absent from the pose.
	Rotation    *[4]float64 // Unit quaternion in (x, y, z, w) order, or nil if absent from the pose.
	Scale       *[3]float64 // Scale, or nil if absent from the pose.
}

// Pose is a set of partial local node transforms indexed by node index.
//
// Poses are usually obtained by sampling an animation and only contain entries
// for the nodes that the animation targets. [BlendPoses] fills the gaps with
// the node values in the document.
type Pose map[uint32]NodePose

// Matrix returns the local transformation matrix of the pose, composed as
// T * R * S and stored in column-major order, as expected by [Node.Matrix].
//
// Absent components fall back to the glTF defaults: [DefaultTranslation],
// [DefaultRotation] and [DefaultScale]. A zero or non-finite rotation is
// treated as [DefaultRotation], so the result is always a valid affine matrix.
// The returned matrix can be composed along a node hierarchy to obtain world
// transforms.
func (p NodePose) Matrix() [16]float64 {
	translation := DefaultTranslation
	if p.Translation != nil && isFinite3(*p.Translation) {
		translation = *p.Translation
	}
	rotation := DefaultRotation
	if p.Rotation != nil && isFinite4(*p.Rotation) {
		if q, ok := normalizeQuat(*p.Rotation); ok {
			rotation = q
		}
	}
	scale := DefaultScale
	if p.Scale != nil && isFinite3(*p.Scale) {
		scale = *p.Scale
	}

	x, y, z, w := rotation[0], rotation[1], rotation[2], rotation[3]
	// Rotation matrix in column-major order.
	var m [16]float64
	m[0] = 1 - 2*(y*y+z*z)
	m[1] = 2 * (x*y + z*w)
	m[2] = 2 * (x*z - y*w)
	m[4] = 2 * (x*y - z*w)
	m[5] = 1 - 2*(x*x+z*z)
	m[6] = 2 * (y*z + x*w)
	m[8] = 2 * (x*z + y*w)
	m[9] = 2 * (y*z - x*w)
	m[10] = 1 - 2*(x*x+y*y)
	// Post-multiply by the scale, which scales each rotation column.
	for row := 0; row < 3; row++ {
		m[row] *= scale[0]
		m[4+row] *= scale[1]
		m[8+row] *= scale[2]
	}
	m[12], m[13], m[14] = translation[0], translation[1], translation[2]
	m[15] = 1
	return m
}

// WorldMatrix returns the world-space matrix of the node at index, computed by
// composing the local T * R * S matrices from the scene roots down to the node.
//
// Nodes that are not part of the pose contribute their document transform, so
// the result reflects the whole scene instead of only the posed nodes. Nodes
// that define a matrix in the document contribute that matrix.
//
// The returned matrix is stored in column-major order and is suitable for
// placing vertices in scene space. The document and the pose are not modified.
//
// The node index, and any ancestor in its chain, must exist in the document;
// otherwise [ErrNodeIndexOutOfRange] is returned. A cycle in the parent chain
// returns [ErrHierarchyCycle], and a node that both defines a matrix and has an
// entry in the pose returns [ErrMatrixTRSConflict].
func (p Pose) WorldMatrix(doc *Document, index uint32) ([16]float64, error) {
	if doc == nil {
		return emptyMatrix, ErrNilDocument
	}
	if uint64(index) >= uint64(len(doc.Nodes)) {
		return emptyMatrix, fmt.Errorf("%w: %d", ErrNodeIndexOutOfRange, index)
	}
	parents := nodeParents(doc)

	// Collect the chain from the node up to its root.
	chain := make([]uint32, 0, 8)
	visited := make(map[uint32]struct{}, 8)
	for current := index; ; {
		if _, ok := visited[current]; ok {
			return emptyMatrix, fmt.Errorf("%w: node %d", ErrHierarchyCycle, current)
		}
		visited[current] = struct{}{}
		chain = append(chain, current)
		parent, ok := parents[current]
		if !ok {
			break
		}
		current = parent
	}

	// Compose world = root * ... * parent * node.
	world := DefaultMatrix
	for i := len(chain) - 1; i >= 0; i-- {
		local, err := p.localMatrix(doc, chain[i])
		if err != nil {
			return emptyMatrix, err
		}
		world = mulMatrix(world, local)
	}
	return world, nil
}

// WorldMatrices is the [Pose.WorldMatrix] variant that returns the world
// matrices of every node in the document, indexed by node index. It follows the
// same validation rules as [Pose.WorldMatrix].
func (p Pose) WorldMatrices(doc *Document) ([][16]float64, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}
	parents := nodeParents(doc)
	world := make([][16]float64, len(doc.Nodes))
	// resolve computes the world matrix of a node, memoizing intermediate
	// results so that deep or shared hierarchies are only visited once.
	resolved := make([]bool, len(doc.Nodes))
	var resolve func(index uint32, depth int) ([16]float64, error)
	resolve = func(index uint32, depth int) ([16]float64, error) {
		if resolved[index] {
			return world[index], nil
		}
		if depth > len(doc.Nodes) {
			return emptyMatrix, fmt.Errorf("%w: node %d", ErrHierarchyCycle, index)
		}
		local, err := p.localMatrix(doc, index)
		if err != nil {
			return emptyMatrix, err
		}
		parent, ok := parents[index]
		if ok {
			parentWorld, err := resolve(parent, depth+1)
			if err != nil {
				return emptyMatrix, err
			}
			world[index] = mulMatrix(parentWorld, local)
		} else {
			world[index] = local
		}
		resolved[index] = true
		return world[index], nil
	}
	for index := uint32(0); index < uint32(len(doc.Nodes)); index++ {
		if _, err := resolve(index, 0); err != nil {
			return nil, err
		}
	}
	return world, nil
}

// localMatrix returns the local matrix of a node, taking the pose entry if it
// exists and the document transform for any component absent from the pose.
func (p Pose) localMatrix(doc *Document, index uint32) ([16]float64, error) {
	if uint64(index) >= uint64(len(doc.Nodes)) {
		return emptyMatrix, fmt.Errorf("%w: %d", ErrNodeIndexOutOfRange, index)
	}
	node := doc.Nodes[index]
	pose, posed := p[index]
	hasMatrix := node != nil && node.Matrix != emptyMatrix && node.Matrix != DefaultMatrix
	if hasMatrix && posed {
		return emptyMatrix, fmt.Errorf("%w: node %d", ErrMatrixTRSConflict, index)
	}
	if hasMatrix {
		return node.Matrix, nil
	}
	if !posed {
		return nodePose(node).Matrix(), nil
	}
	// Fill the components absent from the pose with the node values, matching
	// the semantics of BlendPoses.
	effective := nodePose(node)
	if pose.Translation != nil {
		effective.Translation = pose.Translation
	}
	if pose.Rotation != nil {
		effective.Rotation = pose.Rotation
	}
	if pose.Scale != nil {
		effective.Scale = pose.Scale
	}
	return effective.Matrix(), nil
}

// nodeParents returns the parent of every child node in the document.
//
// Child indices that are out of range are ignored. If a node is listed as the
// child of more than one parent, which a glTF scene tree forbids, the lowest
// parent index wins so that the result does not depend on map iteration or
// document order.
func nodeParents(doc *Document) map[uint32]uint32 {
	parents := make(map[uint32]uint32, len(doc.Nodes))
	for index, node := range doc.Nodes {
		if node == nil {
			continue
		}
		for _, child := range node.Children {
			if uint64(child) >= uint64(len(doc.Nodes)) {
				continue
			}
			parent := uint32(index)
			if existing, ok := parents[child]; ok && existing < parent {
				continue
			}
			parents[child] = parent
		}
	}
	return parents
}

// nodePose returns the local transform of a node as a fully specified pose.
func nodePose(node *Node) NodePose {
	if node == nil {
		return NodePose{}
	}
	translation := node.TranslationOrDefault()
	rotation := node.RotationOrDefault()
	scale := node.ScaleOrDefault()
	return NodePose{Translation: &translation, Rotation: &rotation, Scale: &scale}
}

// mulMatrix multiplies two column-major 4x4 matrices.
func mulMatrix(a, b [16]float64) [16]float64 {
	var out [16]float64
	for col := 0; col < 4; col++ {
		for row := 0; row < 4; row++ {
			var sum float64
			for k := 0; k < 4; k++ {
				sum += a[k*4+row] * b[col*4+k]
			}
			out[col*4+row] = sum
		}
	}
	return out
}

// BlendPoses blends two sampled node poses into a new, independent pose
// without modifying the document, a or b.
//
// weight is the blend factor: 0 returns the effective values of a, 1 returns
// the effective values of b, and values in between weight the two poses
// linearly. Translation and scale are interpolated component-wise. Rotation is
// interpolated along the shortest arc and the result is always normalized, so
// quaternions q and -q, which represent the same rotation, are handled
// equivalently. The endpoints preserve the normalized rotation of the
// corresponding pose.
//
// A component that is absent (nil) from a pose takes the value of the node in
// the document, as returned by [Node.TranslationOrDefault],
// [Node.RotationOrDefault] and [Node.ScaleOrDefault]. Consequently, a node
// that is absent from one of the poses blends from or towards its document
// transform. Nodes absent from both poses are not part of the result; they
// keep their document transform.
//
// The returned pose contains an entry for every node referenced by a or b, and
// every component of every entry is set. Nodes are processed in ascending
// index order, so validation errors are deterministic.
//
// Nodes that define a matrix cannot be blended as TRS and return
// [ErrMatrixTRSConflict]. Indices outside the document return
// [ErrNodeIndexOutOfRange], an invalid weight returns [ErrWeightOutOfRange],
// and non-finite values or a non-normalizable quaternion return
// [ErrInvalidPose]. All these errors wrap their corresponding sentinel and can
// be tested with [errors.Is].
func BlendPoses(doc *Document, a, b Pose, weight float64) (Pose, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}
	if math.IsNaN(weight) || weight < 0 || weight > 1 {
		return nil, fmt.Errorf("%w: %v", ErrWeightOutOfRange, weight)
	}

	indices := poseIndices(a, b)
	result := make(Pose, len(indices))
	for _, index := range indices {
		if uint64(index) >= uint64(len(doc.Nodes)) {
			return nil, fmt.Errorf("%w: %d", ErrNodeIndexOutOfRange, index)
		}
		node := doc.Nodes[index]
		if node != nil && node.Matrix != emptyMatrix && node.Matrix != DefaultMatrix {
			return nil, fmt.Errorf("%w: node %d", ErrMatrixTRSConflict, index)
		}
		defaultTranslation, defaultRotation, defaultScale := nodeTRS(node)

		ta, ra, sa, err := effectiveTRS(index, a[index], defaultTranslation, defaultRotation, defaultScale)
		if err != nil {
			return nil, err
		}
		tb, rb, sb, err := effectiveTRS(index, b[index], defaultTranslation, defaultRotation, defaultScale)
		if err != nil {
			return nil, err
		}

		translation := lerp3(ta, tb, weight)
		rotation := slerp(ra, rb, weight)
		scale := lerp3(sa, sb, weight)
		result[index] = NodePose{
			Translation: &translation,
			Rotation:    &rotation,
			Scale:       &scale,
		}
	}
	return result, nil
}

// poseIndices returns the sorted union of the node indices referenced by a and b.
func poseIndices(a, b Pose) []uint32 {
	seen := make(map[uint32]struct{}, len(a)+len(b))
	for index := range a {
		seen[index] = struct{}{}
	}
	for index := range b {
		seen[index] = struct{}{}
	}
	indices := make([]uint32, 0, len(seen))
	for index := range seen {
		indices = append(indices, index)
	}
	sort.Slice(indices, func(i, j int) bool { return indices[i] < indices[j] })
	return indices
}

// nodeTRS returns the document transform of a node, or the glTF defaults if
// the node is nil.
func nodeTRS(node *Node) (translation [3]float64, rotation [4]float64, scale [3]float64) {
	if node == nil {
		return DefaultTranslation, DefaultRotation, DefaultScale
	}
	return node.TranslationOrDefault(), node.RotationOrDefault(), node.ScaleOrDefault()
}

// effectiveTRS resolves the components of a pose entry, falling back to the
// document defaults, and validates the result.
func effectiveTRS(index uint32, pose NodePose, defaultTranslation [3]float64, defaultRotation [4]float64, defaultScale [3]float64) (translation [3]float64, rotation [4]float64, scale [3]float64, err error) {
	translation, rotation, scale = defaultTranslation, defaultRotation, defaultScale
	if pose.Translation != nil {
		translation = *pose.Translation
	}
	if pose.Rotation != nil {
		rotation = *pose.Rotation
	}
	if pose.Scale != nil {
		scale = *pose.Scale
	}
	if !isFinite3(translation) || !isFinite4(rotation) || !isFinite3(scale) {
		return translation, rotation, scale, fmt.Errorf("%w: node %d", ErrInvalidPose, index)
	}
	rotation, ok := normalizeQuat(rotation)
	if !ok {
		return translation, rotation, scale, fmt.Errorf("%w: node %d", ErrInvalidPose, index)
	}
	return translation, rotation, scale, nil
}

// lerp3 interpolates two 3D vectors. The endpoints are preserved exactly.
func lerp3(a, b [3]float64, weight float64) [3]float64 {
	if weight == 0 {
		return a
	}
	if weight == 1 {
		return b
	}
	return [3]float64{
		a[0] + (b[0]-a[0])*weight,
		a[1] + (b[1]-a[1])*weight,
		a[2] + (b[2]-a[2])*weight,
	}
}

// slerp interpolates two unit quaternions along the shortest arc. The result is
// normalized. The endpoints preserve the normalized input quaternions.
func slerp(a, b [4]float64, weight float64) [4]float64 {
	if weight == 0 {
		return a
	}
	if weight == 1 {
		return b
	}
	dot := a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3]
	// q and -q represent the same rotation. Flip one of them so that the
	// interpolation always takes the shortest arc.
	if dot < 0 {
		b = [4]float64{-b[0], -b[1], -b[2], -b[3]}
		dot = -dot
	}
	if dot > 1 {
		dot = 1
	}
	if dot > 0.9995 {
		// The inputs are nearly identical; a normalized linear interpolation
		// is both accurate and numerically stable.
		q, _ := normalizeQuat([4]float64{
			a[0] + (b[0]-a[0])*weight,
			a[1] + (b[1]-a[1])*weight,
			a[2] + (b[2]-a[2])*weight,
			a[3] + (b[3]-a[3])*weight,
		})
		return q
	}
	theta0 := math.Acos(dot)
	sinTheta0 := math.Sin(theta0)
	if sinTheta0 == 0 {
		return a
	}
	sa := math.Sin((1-weight)*theta0) / sinTheta0
	sb := math.Sin(weight*theta0) / sinTheta0
	q, ok := normalizeQuat([4]float64{
		sa*a[0] + sb*b[0],
		sa*a[1] + sb*b[1],
		sa*a[2] + sb*b[2],
		sa*a[3] + sb*b[3],
	})
	if !ok {
		return a
	}
	return q
}

// normalizeQuat returns the unit quaternion in the direction of q. It reports
// false if q is zero or cannot be normalized.
func normalizeQuat(q [4]float64) ([4]float64, bool) {
	// math.Hypot avoids overflow and underflow for intermediate squares.
	norm := math.Hypot(math.Hypot(q[0], q[1]), math.Hypot(q[2], q[3]))
	if norm == 0 || !isFinite(norm) {
		return q, false
	}
	return [4]float64{q[0] / norm, q[1] / norm, q[2] / norm, q[3] / norm}, true
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinite3(v [3]float64) bool {
	return isFinite(v[0]) && isFinite(v[1]) && isFinite(v[2])
}

func isFinite4(v [4]float64) bool {
	return isFinite(v[0]) && isFinite(v[1]) && isFinite(v[2]) && isFinite(v[3])
}
