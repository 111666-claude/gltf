package gltf

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

func poseQuatY(angle float64) [4]float64 {
	half := angle / 2
	return [4]float64{0, math.Sin(half), 0, math.Cos(half)}
}

func TestBlendPoses_WalkToRunExample(t *testing.T) {
	// A two-node rig: the root moves from x=0 to x=8 and grows from 1 to 3,
	// while the child rotates about Y from 0 to 180 degrees.
	doc := &Document{Nodes: []*Node{
		{Children: []uint32{1}, Translation: [3]float64{0, 0, 0}, Scale: [3]float64{1, 1, 1}},
		{},
	}}
	idle := Pose{
		0: {Translation: &[3]float64{0, 0, 0}, Scale: &[3]float64{1, 1, 1}},
		1: {Rotation: &[4]float64{0, 0, 0, 1}},
	}
	run := Pose{
		0: {Translation: &[3]float64{8, 0, 0}, Scale: &[3]float64{3, 3, 3}},
		1: {Rotation: &[4]float64{0, 1, 0, 0}},
	}

	got, err := BlendPoses(doc, idle, run, 0.25)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if wantT := [3]float64{2, 0, 0}; !poseNear3(*got[0].Translation, wantT, 1e-12) {
		t.Errorf("translation = %v, want %v", *got[0].Translation, wantT)
	}
	if wantS := [3]float64{1.5, 1.5, 1.5}; !poseNear3(*got[0].Scale, wantS, 1e-12) {
		t.Errorf("scale = %v, want %v", *got[0].Scale, wantS)
	}
	wantR := poseQuatY(math.Pi / 4)
	if !poseNear4(*got[1].Rotation, wantR, 1e-12) {
		t.Errorf("rotation = %v, want %v", *got[1].Rotation, wantR)
	}
	if n := poseNorm4(*got[1].Rotation); math.Abs(n-1) > 1e-12 {
		t.Errorf("rotation norm = %v, want 1", n)
	}
}

func TestBlendPoses_RotationShortestArcAndSign(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}}}
	a := Pose{0: NodePose{Rotation: &[4]float64{0, 0, 0, 1}}}
	plus := Pose{0: NodePose{Rotation: &[4]float64{0, 0, 0.7071067811865476, 0.7071067811865476}}}
	minus := Pose{0: NodePose{Rotation: &[4]float64{0, 0, -0.7071067811865476, -0.7071067811865476}}}

	gotPlus, err := BlendPoses(doc, a, plus, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	gotMinus, err := BlendPoses(doc, a, minus, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if !poseNear4(*gotPlus[0].Rotation, *gotMinus[0].Rotation, 1e-12) {
		t.Errorf("q and -q blended differently: %v vs %v", *gotPlus[0].Rotation, *gotMinus[0].Rotation)
	}
	// A quarter turn about Z.
	want := [4]float64{0, 0, math.Sin(math.Pi / 8), math.Cos(math.Pi / 8)}
	if !poseNear4(*gotPlus[0].Rotation, want, 1e-12) {
		t.Errorf("rotation = %v, want %v", *gotPlus[0].Rotation, want)
	}
}

func TestBlendPoses_MissingComponentsUseNodeDefaults(t *testing.T) {
	doc := &Document{Nodes: []*Node{
		{Translation: [3]float64{4, 0, 0}, Scale: [3]float64{2, 2, 2}, Rotation: [4]float64{0, 0, 0, 1}},
	}}
	// a only overrides translation, b only overrides scale.
	at := [3]float64{0, 0, 0}
	bs := [3]float64{3, 3, 3}
	a := Pose{0: NodePose{Translation: &at}}
	b := Pose{0: NodePose{Scale: &bs}}

	got, err := BlendPoses(doc, a, b, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if gotT := *got[0].Translation; !poseNear3(gotT, [3]float64{2, 0, 0}, 1e-12) {
		t.Errorf("translation = %v, want [2 0 0]", gotT)
	}
	if gotS := *got[0].Scale; !poseNear3(gotS, [3]float64{2.5, 2.5, 2.5}, 1e-12) {
		t.Errorf("scale = %v, want [2.5 2.5 2.5]", gotS)
	}
	// Rotation is absent from both and must stay at the node value.
	if gotR := *got[0].Rotation; !poseNear4(gotR, [4]float64{0, 0, 0, 1}, 1e-12) {
		t.Errorf("rotation = %v, want identity", gotR)
	}
}

func TestBlendPoses_MissingNodeUsesDefaultTransform(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}, {}}}
	// Only node 1 is animated. Node 0 keeps its document transform.
	b := Pose{1: NodePose{Translation: &[3]float64{0, 4, 0}}}
	got, err := BlendPoses(doc, nil, b, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if _, ok := got[0]; ok {
		t.Errorf("node 0 should not be part of the result")
	}
	node1, ok := got[1]
	if !ok {
		t.Fatalf("node 1 missing from result")
	}
	if !poseNear3(*node1.Translation, [3]float64{0, 2, 0}, 1e-12) {
		t.Errorf("translation = %v, want [0 2 0]", *node1.Translation)
	}
	if !poseNear3(*node1.Scale, DefaultScale, 1e-12) {
		t.Errorf("scale = %v, want %v", *node1.Scale, DefaultScale)
	}
	if !poseNear4(*node1.Rotation, DefaultRotation, 1e-12) {
		t.Errorf("rotation = %v, want %v", *node1.Rotation, DefaultRotation)
	}
}

func TestBlendPoses_UnionOfNodes(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}, {}, {}}}
	a := Pose{2: NodePose{}, 0: NodePose{}}
	b := Pose{1: NodePose{}, 2: NodePose{}}
	got, err := BlendPoses(doc, a, b, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(result) = %d, want 3", len(got))
	}
	for i := uint32(0); i < 3; i++ {
		p, ok := got[i]
		if !ok {
			t.Fatalf("node %d missing from result", i)
		}
		if p.Translation == nil || p.Rotation == nil || p.Scale == nil {
			t.Errorf("node %d has missing components: %+v", i, p)
		}
	}
}

func TestBlendPoses_DoesNotMutateInputs(t *testing.T) {
	doc := &Document{Nodes: []*Node{
		{Translation: [3]float64{1, 2, 3}, Scale: [3]float64{2, 2, 2}},
		{},
	}}
	at := [3]float64{0, 0, 0}
	bt := [3]float64{8, 0, 0}
	br := [4]float64{0, 1, 0, 0}
	a := Pose{0: NodePose{Translation: &at}}
	b := Pose{0: NodePose{Translation: &bt, Rotation: &br}}
	docBefore := &Document{Nodes: []*Node{
		{Translation: [3]float64{1, 2, 3}, Scale: [3]float64{2, 2, 2}},
		{},
	}}
	aBefore := Pose{0: NodePose{Translation: &at}}
	bBefore := Pose{0: NodePose{Translation: &bt, Rotation: &br}}

	if _, err := BlendPoses(doc, a, b, 0.5); err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if !reflect.DeepEqual(doc, docBefore) {
		t.Errorf("document was mutated: %+v", doc)
	}
	if !reflect.DeepEqual(a, aBefore) {
		t.Errorf("pose a was mutated: %+v", a)
	}
	if !reflect.DeepEqual(b, bBefore) {
		t.Errorf("pose b was mutated: %+v", b)
	}
}

func TestBlendPoses_OutputIsIndependent(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}}}
	at := [3]float64{0, 0, 0}
	a := Pose{0: NodePose{Translation: &at}}
	got, err := BlendPoses(doc, a, a, 1)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	*got[0].Translation = [3]float64{9, 9, 9}
	if *a[0].Translation != at {
		t.Errorf("mutating the result changed the input pose")
	}
}

func TestBlendPoses_Endpoints(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}, {}}}
	at := [3]float64{1, 2, 3}
	bt := [3]float64{4, 5, 6}
	ar := [4]float64{0, 0.7071067811865476, 0, 0.7071067811865476}
	br := [4]float64{0, 0, 0.7071067811865476, 0.7071067811865476}
	a := Pose{0: NodePose{Translation: &at, Rotation: &ar}}
	b := Pose{0: NodePose{Translation: &bt, Rotation: &br}}

	gotA, err := BlendPoses(doc, a, b, 0)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if !poseNear3(*gotA[0].Translation, at, 1e-12) || !poseNear4(*gotA[0].Rotation, ar, 1e-12) {
		t.Errorf("weight 0 = %+v, want pose a", gotA[0])
	}
	gotB, err := BlendPoses(doc, a, b, 1)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if !poseNear3(*gotB[0].Translation, bt, 1e-12) || !poseNear4(*gotB[0].Rotation, br, 1e-12) {
		t.Errorf("weight 1 = %+v, want pose b", gotB[0])
	}
}

func TestBlendPoses_NormalizesInputRotation(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}}}
	a := Pose{0: NodePose{Rotation: &[4]float64{0, 0, 0, 2}}}
	b := Pose{0: NodePose{Rotation: &[4]float64{0, 0, 0, 2}}}
	got, err := BlendPoses(doc, a, b, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	if !poseNear4(*got[0].Rotation, [4]float64{0, 0, 0, 1}, 1e-12) {
		t.Errorf("rotation = %v, want identity", *got[0].Rotation)
	}
}

func TestBlendPoses_Errors(t *testing.T) {
	doc := &Document{Nodes: []*Node{
		{},
		{Matrix: [16]float64{2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 1}},
	}}
	nan := math.NaN()
	inf := math.Inf(1)
	bad := [3]float64{0, nan, 0}
	zeroQuat := [4]float64{0, 0, 0, 0}
	good := Pose{0: NodePose{}}

	tests := []struct {
		name   string
		doc    *Document
		a      Pose
		b      Pose
		weight float64
		want   error
	}{
		{"nil document", nil, good, good, 0.5, ErrNilDocument},
		{"negative weight", doc, good, good, -0.1, ErrWeightOutOfRange},
		{"weight above one", doc, good, good, 1.1, ErrWeightOutOfRange},
		{"nan weight", doc, good, good, nan, ErrWeightOutOfRange},
		{"positive inf weight", doc, good, good, inf, ErrWeightOutOfRange},
		{"node out of range in a", doc, Pose{2: NodePose{}}, nil, 0.5, ErrNodeIndexOutOfRange},
		{"node out of range in b", doc, nil, Pose{99: NodePose{}}, 0.5, ErrNodeIndexOutOfRange},
		{"matrix node", doc, Pose{1: NodePose{}}, nil, 0.5, ErrMatrixTRSConflict},
		{"nan translation", doc, Pose{0: NodePose{Translation: &bad}}, good, 0.5, ErrInvalidPose},
		{"zero quaternion", doc, Pose{0: NodePose{Rotation: &zeroQuat}}, good, 0.5, ErrInvalidPose},
		{"inf scale", doc, good, Pose{0: NodePose{Scale: &[3]float64{1, 1, inf}}}, 0.5, ErrInvalidPose},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BlendPoses(tt.doc, tt.a, tt.b, tt.weight)
			if !errors.Is(err, tt.want) {
				t.Fatalf("BlendPoses() error = %v, want %v", err, tt.want)
			}
			if got != nil {
				t.Errorf("BlendPoses() pose = %v, want nil", got)
			}
		})
	}
}

func TestBlendPoses_DeterministicErrorOrder(t *testing.T) {
	doc := &Document{Nodes: []*Node{{}}}
	_, err := BlendPoses(doc, Pose{5: NodePose{}, 3: NodePose{}}, nil, 0.5)
	if !errors.Is(err, ErrNodeIndexOutOfRange) {
		t.Fatalf("BlendPoses() error = %v, want %v", err, ErrNodeIndexOutOfRange)
	}
	if want := "gltf: pose node index out of range: 3"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

func TestBlendPoses_NestedHierarchyWorldTransform(t *testing.T) {
	// root -> child, both animated.
	doc := &Document{
		Nodes: []*Node{
			{Children: []uint32{1}},
			{},
		},
		Scenes: []*Scene{{Nodes: []uint32{0}}},
	}
	rootT := [3]float64{0, 0, 0}
	childT := [3]float64{1, 0, 0}
	a := Pose{
		0: NodePose{Translation: &rootT},
		1: NodePose{Translation: &childT},
	}
	rootB := [3]float64{2, 0, 0}
	childB := [3]float64{0, 2, 0}
	b := Pose{
		0: NodePose{Translation: &rootB},
		1: NodePose{Translation: &childB},
	}

	got, err := BlendPoses(doc, a, b, 0.5)
	if err != nil {
		t.Fatalf("BlendPoses() error = %v", err)
	}
	world, err := got.WorldMatrices(doc)
	if err != nil {
		t.Fatalf("WorldMatrices() error = %v", err)
	}
	// At weight 0.5 root sits at x=1 and child at (0.5, 1, 0),
	// so the child origin is at (1.5, 1, 0) in world space.
	origin := [3]float64{world[1][12], world[1][13], world[1][14]}
	if !poseNear3(origin, [3]float64{1.5, 1, 0}, 1e-12) {
		t.Errorf("world child origin = %v, want [1.5 1 0]", origin)
	}
	single, err := got.WorldMatrix(doc, 1)
	if err != nil {
		t.Fatalf("WorldMatrix() error = %v", err)
	}
	if single != world[1] {
		t.Errorf("WorldMatrix(1) = %v, want %v", single, world[1])
	}
}

func TestPose_WorldMatrix_UsesDocumentTransformForUnposedNodes(t *testing.T) {
	doc := &Document{
		Nodes: []*Node{
			{Children: []uint32{1}, Translation: [3]float64{10, 0, 0}},
			{Children: []uint32{2}},
			{},
		},
	}
	// Only the leaf is posed; the two ancestors keep their document transform.
	leafT := [3]float64{0, 0, 5}
	pose := Pose{2: NodePose{Translation: &leafT}}
	world, err := pose.WorldMatrix(doc, 2)
	if err != nil {
		t.Fatalf("WorldMatrix() error = %v", err)
	}
	origin := [3]float64{world[12], world[13], world[14]}
	if !poseNear3(origin, [3]float64{10, 0, 5}, 1e-12) {
		t.Errorf("world origin = %v, want [10 0 5]", origin)
	}
}

func TestPose_WorldMatrix_MergesPartialPoseWithNode(t *testing.T) {
	doc := &Document{Nodes: []*Node{
		{Translation: [3]float64{10, 0, 0}, Scale: [3]float64{2, 2, 2}},
	}}
	// The pose only rotates the node, so its document translation and scale
	// must still apply.
	rotation := [4]float64{0, 0.7071067811865476, 0, 0.7071067811865476}
	pose := Pose{0: NodePose{Rotation: &rotation}}
	world, err := pose.WorldMatrix(doc, 0)
	if err != nil {
		t.Fatalf("WorldMatrix() error = %v", err)
	}
	origin := [3]float64{world[12], world[13], world[14]}
	if !poseNear3(origin, [3]float64{10, 0, 0}, 1e-12) {
		t.Errorf("world origin = %v, want [10 0 0]", origin)
	}
	// The X axis is rotated to -Z and scaled by 2.
	xAxis := [3]float64{world[0], world[1], world[2]}
	if !poseNear3(xAxis, [3]float64{0, 0, -2}, 1e-12) {
		t.Errorf("world x axis = %v, want [0 0 -2]", xAxis)
	}
}

func TestPose_WorldMatrix_Errors(t *testing.T) {
	cyclic := &Document{Nodes: []*Node{
		{Children: []uint32{1}},
		{Children: []uint32{0}},
	}}
	matrixNode := &Document{Nodes: []*Node{
		{Matrix: [16]float64{2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 1}},
	}}
	tests := []struct {
		name     string
		doc      *Document
		pose     Pose
		index    uint32
		want     error
		checkAll bool
	}{
		{"nil document", nil, nil, 0, ErrNilDocument, false},
		{"index out of range", &Document{Nodes: []*Node{{}}}, nil, 3, ErrNodeIndexOutOfRange, false},
		{"cycle", cyclic, nil, 0, ErrHierarchyCycle, true},
		{"matrix and pose conflict", matrixNode, Pose{0: NodePose{}}, 0, ErrMatrixTRSConflict, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.pose.WorldMatrix(tt.doc, tt.index); !errors.Is(err, tt.want) {
				t.Fatalf("WorldMatrix() error = %v, want %v", err, tt.want)
			}
			if !tt.checkAll {
				return
			}
			if _, err := tt.pose.WorldMatrices(tt.doc); !errors.Is(err, tt.want) {
				t.Fatalf("WorldMatrices() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPose_WorldMatrix_MatrixNodeUsesDocumentMatrix(t *testing.T) {
	doc := &Document{Nodes: []*Node{
		{Children: []uint32{1}},
		{Matrix: [16]float64{2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 2, 0, 1, 2, 3, 1}},
	}}
	rootT := [3]float64{5, 0, 0}
	pose := Pose{0: NodePose{Translation: &rootT}}
	world, err := pose.WorldMatrix(doc, 1)
	if err != nil {
		t.Fatalf("WorldMatrix() error = %v", err)
	}
	origin := [3]float64{world[12], world[13], world[14]}
	if !poseNear3(origin, [3]float64{6, 2, 3}, 1e-12) {
		t.Errorf("world origin = %v, want [6 2 3]", origin)
	}
}

func TestPose_WorldMatrices_MatchesWorldMatrix(t *testing.T) {
	doc := &Document{Nodes: []*Node{
		{Children: []uint32{1, 2}},
		{Children: []uint32{3}},
		{},
		{},
	}}
	all, err := Pose{}.WorldMatrices(doc)
	if err != nil {
		t.Fatalf("WorldMatrices() error = %v", err)
	}
	for index := uint32(0); index < uint32(len(doc.Nodes)); index++ {
		one, err := Pose{}.WorldMatrix(doc, index)
		if err != nil {
			t.Fatalf("WorldMatrix(%d) error = %v", index, err)
		}
		if one != all[index] {
			t.Errorf("WorldMatrix(%d) = %v, want %v", index, one, all[index])
		}
	}
}

func TestNodePose_Matrix(t *testing.T) {
	tests := []struct {
		name string
		pose NodePose
		want [16]float64
	}{
		{
			name: "defaults",
			pose: NodePose{},
			want: DefaultMatrix,
		},
		{
			name: "translation scale",
			pose: NodePose{
				Translation: &[3]float64{1, 2, 3},
				Scale:       &[3]float64{2, 3, 4},
			},
			want: [16]float64{2, 0, 0, 0, 0, 3, 0, 0, 0, 0, 4, 0, 1, 2, 3, 1},
		},
		{
			name: "quarter turn y",
			pose: NodePose{
				Rotation: &[4]float64{0, 0.7071067811865476, 0, 0.7071067811865476},
			},
			want: [16]float64{
				0, 0, -1, 0,
				0, 1, 0, 0,
				1, 0, 0, 0,
				0, 0, 0, 1,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.pose.Matrix()
			for i := range tt.want {
				if math.Abs(got[i]-tt.want[i]) > 1e-12 {
					t.Errorf("Matrix()[%d] = %v, want %v (got %v)", i, got[i], tt.want[i], got)
					break
				}
			}
		})
	}
}

func poseNear3(a, b [3]float64, eps float64) bool {
	for i := range a {
		if math.Abs(a[i]-b[i]) > eps {
			return false
		}
	}
	return true
}

func poseNear4(a, b [4]float64, eps float64) bool {
	for i := range a {
		if math.Abs(a[i]-b[i]) > eps {
			return false
		}
	}
	return true
}

func poseNorm4(a [4]float64) float64 {
	return math.Sqrt(a[0]*a[0] + a[1]*a[1] + a[2]*a[2] + a[3]*a[3])
}
