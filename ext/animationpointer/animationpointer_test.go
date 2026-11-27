package animationpointer_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/ext/animationpointer"
	"github.com/qmuntal/gltf/modeler"
)

func floatEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func vec4Equal(a, b [4]float64) bool {
	for i := range a {
		if !floatEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func newDamageDoc() *gltf.Document {
	doc := gltf.NewDocument()
	doc.ExtensionsUsed = []string{animationpointer.ExtensionName}
	input := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0, 1})
	colorOutput := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, [][4]float32{
		{1, 0, 0, 1},
		{0, 0, 1, 1},
	})
	metallicOutput := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0.2, 0.8})
	roughnessOutput := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0.4, 0.6})
	doc.Materials = []*gltf.Material{{
		Name: "damageMaterial",
		PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
			BaseColorFactor: &[4]float64{1, 0, 0, 1},
			MetallicFactor:  gltf.Float(0.2),
			RoughnessFactor: gltf.Float(0.4),
		},
	}}
	doc.Animations = []*gltf.Animation{{
		Name: "damage",
		Samplers: []*gltf.AnimationSampler{
			{Input: input, Output: colorOutput, Interpolation: gltf.InterpolationLinear},
			{Input: input, Output: metallicOutput, Interpolation: gltf.InterpolationStep},
			{Input: input, Output: roughnessOutput, Interpolation: gltf.InterpolationLinear},
		},
		Channels: []*gltf.AnimationChannel{
			pointerChannel(0, "/materials/0/pbrMetallicRoughness/baseColorFactor"),
			pointerChannel(1, "/materials/0/pbrMetallicRoughness/metallicFactor"),
			pointerChannel(2, "/materials/0/pbrMetallicRoughness/roughnessFactor"),
		},
	}}
	return doc
}

func pointerChannel(sampler int, pointer string) *gltf.AnimationChannel {
	return &gltf.AnimationChannel{
		Sampler: sampler,
		Target: gltf.AnimationChannelTarget{
			Path: animationpointer.TargetPath,
			Extensions: gltf.Extensions{
				animationpointer.ExtensionName: &animationpointer.Pointer{Pointer: pointer},
			},
		},
	}
}

func TestPointer_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		want    animationpointer.Pointer
		wantErr bool
	}{
		{"base", `{"pointer":"/materials/0/pbrMetallicRoughness/baseColorFactor"}`, animationpointer.Pointer{Pointer: "/materials/0/pbrMetallicRoughness/baseColorFactor"}, false},
		{"missing pointer", `{}`, animationpointer.Pointer{}, true},
		{"unknown property", `{"pointer":"/materials/0","extra":1}`, animationpointer.Pointer{}, true},
		{"malformed json", `{"pointer":`, animationpointer.Pointer{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var p animationpointer.Pointer
			err := json.Unmarshal([]byte(tt.data), &p)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Pointer.UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && p != tt.want {
				t.Fatalf("Pointer.UnmarshalJSON() = %v, want %v", p, tt.want)
			}
		})
	}
}

func TestPointer_MarshalJSON(t *testing.T) {
	p := &animationpointer.Pointer{Pointer: "/materials/0/pbrMetallicRoughness/metallicFactor"}
	got, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("Pointer.MarshalJSON() error = %v", err)
	}
	want := `{"pointer":"/materials/0/pbrMetallicRoughness/metallicFactor"}`
	if string(got) != want {
		t.Fatalf("Pointer.MarshalJSON() = %s, want %s", got, want)
	}
}

func TestMaterialAnimations_Valid(t *testing.T) {
	doc := newDamageDoc()
	got, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("MaterialAnimations() returned %d channels, want 3", len(got))
	}
	want := []animationpointer.MaterialPointer{
		{Animation: 0, Channel: 0, Material: 0, Factor: animationpointer.BaseColorFactor, Interpolation: gltf.InterpolationLinear},
		{Animation: 0, Channel: 1, Material: 0, Factor: animationpointer.MetallicFactor, Interpolation: gltf.InterpolationStep},
		{Animation: 0, Channel: 2, Material: 0, Factor: animationpointer.RoughnessFactor, Interpolation: gltf.InterpolationLinear},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MaterialAnimations() = %v, want %v", got, want)
	}
}

func TestMaterialAnimations_IgnoresNodeChannels(t *testing.T) {
	doc := newDamageDoc()
	// A conventional node animation channel must be left untouched and ignored.
	doc.Animations[0].Channels = append(doc.Animations[0].Channels, &gltf.AnimationChannel{
		Sampler: 0,
		Target:  gltf.AnimationChannelTarget{Node: gltf.Index(0), Path: gltf.TRSRotation},
	})
	got, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("MaterialAnimations() returned %d channels, want 3", len(got))
	}
	// The original node channel must remain in the document unchanged.
	last := doc.Animations[0].Channels[3]
	if last.Target.Path != gltf.TRSRotation || last.Target.Node == nil {
		t.Fatalf("node animation channel was modified: %+v", last.Target)
	}
}

func TestMaterialAnimations_DefaultFactors(t *testing.T) {
	// A material with an explicit pbrMetallicRoughness object but omitted
	// factors is valid because the factors have glTF defaults.
	doc := newDamageDoc()
	doc.Materials[0].PBRMetallicRoughness = &gltf.PBRMetallicRoughness{}

	if _, err := animationpointer.MaterialAnimations(doc); err != nil {
		t.Fatalf("MaterialAnimations() error = %v, want nil for defaulted factors", err)
	}

	// The evaluated value must fall back to the glTF defaults.
	pointers, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	metallic := pointers[1]
	if got := animationpointer.MaterialFactorValue(doc, metallic); got != 1.0 {
		t.Fatalf("default metallic factor = %v, want 1", got)
	}
	color := pointers[0]
	if got := animationpointer.MaterialFactorValue(doc, color); got != [4]float64{1, 1, 1, 1} {
		t.Fatalf("default base color factor = %v, want [1 1 1 1]", got)
	}
}

func TestMaterialAnimations_SameTargetInDifferentAnimations(t *testing.T) {
	// The duplicate-target rule is scoped to a single animation: the same
	// material factor targeted from two animations is legal.
	doc := newDamageDoc()
	doc.Animations = append(doc.Animations, doc.Animations[0])
	got, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	if len(got) != 6 {
		t.Fatalf("MaterialAnimations() returned %d channels, want 6", len(got))
	}
}

func TestMaterialAnimations_EscapedJSONPointer(t *testing.T) {
	// RFC 6901 reference token decoding must not confuse an escaped
	// separator with a real pointer segment.
	doc := newDamageDoc()
	// One reference token that decodes to "~materials/0": the escaped slash
	// must not be treated as a real pointer segment.
	setPointer(doc, 0, "/~0materials~10")
	if _, err := animationpointer.MaterialAnimations(doc); err == nil ||
		!strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("MaterialAnimations() error = %v, want unsupported target for escaped token", err)
	}
}

func TestMaterialAnimations_Invalid(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(doc *gltf.Document)
		wantErr string
	}{
		{
			"wrong target path",
			func(doc *gltf.Document) {
				doc.Animations[0].Channels[0].Target.Path = gltf.TRSRotation
			},
			`must use path "pointer"`,
		},
		{
			"node is set",
			func(doc *gltf.Document) {
				doc.Animations[0].Channels[0].Target.Node = gltf.Index(0)
			},
			"must not set node",
		},
		{
			"malformed pointer",
			func(doc *gltf.Document) {
				setPointer(doc, 0, "materials/0")
			},
			"malformed",
		},
		{
			"malformed escape",
			func(doc *gltf.Document) {
				setPointer(doc, 0, "/materials/0/pbrMetallicRoughness/baseColor~2Factor")
			},
			"malformed",
		},
		{
			"empty pointer",
			func(doc *gltf.Document) {
				setPointer(doc, 0, "")
			},
			"must not be empty",
		},
		{
			"unsupported root",
			func(doc *gltf.Document) {
				setPointer(doc, 0, "/nodes/0/translation")
			},
			"unsupported",
		},
		{
			"unsupported material property",
			func(doc *gltf.Document) {
				setPointer(doc, 0, "/materials/0/emissiveFactor")
			},
			"unsupported",
		},
		{
			"invalid material index",
			func(doc *gltf.Document) {
				setPointer(doc, 0, "/materials/9/pbrMetallicRoughness/baseColorFactor")
			},
			"invalid material",
		},
		{
			"missing pbr object",
			func(doc *gltf.Document) {
				doc.Materials[0].PBRMetallicRoughness = nil
			},
			"undefined property",
		},
		{
			"duplicate target",
			func(doc *gltf.Document) {
				// Reuse the VEC4 color sampler so the type check passes and
				// only the duplicate-target rule is violated.
				doc.Animations[0].Channels[1] = pointerChannel(0, "/materials/0/pbrMetallicRoughness/baseColorFactor")
			},
			"more than once",
		},
		{
			"wrong output type for vec4 target",
			func(doc *gltf.Document) {
				doc.Accessors[1].Type = gltf.AccessorScalar
			},
			"output accessor must be VEC4",
		},
		{
			"wrong output type for scalar target",
			func(doc *gltf.Document) {
				doc.Accessors[2].Type = gltf.AccessorVec4
			},
			"output accessor must be SCALAR",
		},
		{
			"cubic spline interpolation",
			func(doc *gltf.Document) {
				doc.Animations[0].Samplers[0].Interpolation = gltf.InterpolationCubicSpline
			},
			"CUBICSPLINE",
		},
		{
			"input output count mismatch",
			func(doc *gltf.Document) {
				doc.Accessors[2].Count = 3
			},
			"does not match input count",
		},
		{
			"input is not scalar",
			func(doc *gltf.Document) {
				doc.Accessors[0].Type = gltf.AccessorVec3
			},
			"input accessor must be SCALAR",
		},
		{
			"invalid sampler index",
			func(doc *gltf.Document) {
				doc.Animations[0].Channels[0].Sampler = 99
			},
			"invalid sampler",
		},
		{
			"invalid output accessor index",
			func(doc *gltf.Document) {
				doc.Animations[0].Samplers[0].Output = 99
			},
			"invalid output accessor",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := newDamageDoc()
			tt.mutate(doc)
			_, err := animationpointer.MaterialAnimations(doc)
			if err == nil {
				t.Fatalf("MaterialAnimations() expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("MaterialAnimations() error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func setPointer(doc *gltf.Document, channel int, pointer string) {
	doc.Animations[0].Channels[channel].Target.Extensions[animationpointer.ExtensionName] =
		&animationpointer.Pointer{Pointer: pointer}
}

func TestEvaluate_BaseColorLinear(t *testing.T) {
	doc := newDamageDoc()
	pointers, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	baseColor := pointers[0]

	tests := []struct {
		t    float64
		want [4]float64
	}{
		{-1, [4]float64{1, 0, 0, 1}}, // before first keyframe clamps to red
		{0, [4]float64{1, 0, 0, 1}},  // first keyframe: red
		{0.25, [4]float64{0.75, 0, 0.25, 1}},
		{0.5, [4]float64{0.5, 0, 0.5, 1}}, // midpoint: red to blue
		{0.75, [4]float64{0.25, 0, 0.75, 1}},
		{1, [4]float64{0, 0, 1, 1}}, // last keyframe: blue
		{2, [4]float64{0, 0, 1, 1}}, // after last keyframe clamps to blue
	}
	for _, tt := range tests {
		got, err := animationpointer.Evaluate(doc, baseColor, tt.t)
		if err != nil {
			t.Fatalf("Evaluate(%v) error = %v", tt.t, err)
		}
		color, ok := got.([4]float64)
		if !ok {
			t.Fatalf("Evaluate(%v) = %T, want [4]float64", tt.t, got)
		}
		if !vec4Equal(color, tt.want) {
			t.Fatalf("Evaluate(%v) = %v, want %v", tt.t, color, tt.want)
		}
	}
}

func TestEvaluate_MidpointIsPurple(t *testing.T) {
	// Explicit acceptance check: the midpoint of the red-to-blue keyframes
	// must be (0.5, 0, 0.5, 1).
	doc := newDamageDoc()
	pointers, _ := animationpointer.MaterialAnimations(doc)
	got, err := animationpointer.Evaluate(doc, pointers[0], 0.5)
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	want := [4]float64{0.5, 0, 0.5, 1}
	if !vec4Equal(got.([4]float64), want) {
		t.Fatalf("midpoint baseColorFactor = %v, want %v", got, want)
	}
}

func TestEvaluate_StepInterpolation(t *testing.T) {
	doc := newDamageDoc()
	pointers, _ := animationpointer.MaterialAnimations(doc)
	metallic := pointers[1] // STEP: 0.2 -> 0.8

	for _, tt := range []struct {
		t    float64
		want float64
	}{
		{0, 0.2},
		{0.5, 0.2}, // STEP holds the previous keyframe
		{0.999, 0.2},
		{1, 0.8},
	} {
		got, err := animationpointer.Evaluate(doc, metallic, tt.t)
		if err != nil {
			t.Fatalf("Evaluate(%v) error = %v", tt.t, err)
		}
		if !floatEqual(got.(float64), tt.want) {
			t.Fatalf("STEP Evaluate(%v) = %v, want %v", tt.t, got, tt.want)
		}
	}
}

func TestEvaluate_LinearScalar(t *testing.T) {
	doc := newDamageDoc()
	pointers, _ := animationpointer.MaterialAnimations(doc)
	roughness := pointers[2] // LINEAR: 0.4 -> 0.6

	got, err := animationpointer.Evaluate(doc, roughness, 0.5)
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if !floatEqual(got.(float64), 0.5) {
		t.Fatalf("LINEAR scalar midpoint = %v, want 0.5", got)
	}
}

func TestEvaluate_DoesNotModifyMaterial(t *testing.T) {
	doc := newDamageDoc()
	pointers, _ := animationpointer.MaterialAnimations(doc)
	before := *doc.Materials[0].PBRMetallicRoughness.BaseColorFactor
	if _, err := animationpointer.Evaluate(doc, pointers[0], 0.5); err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	after := *doc.Materials[0].PBRMetallicRoughness.BaseColorFactor
	if before != after {
		t.Fatalf("material baseColorFactor was modified: before %v after %v", before, after)
	}
}

func TestEvaluate_ComponentTypes(t *testing.T) {
	// Every numeric accessor component type accepted by glTF animation
	// samplers must evaluate to the same floating-point timeline.
	tests := []struct {
		name      string
		data      any
		normalize bool
	}{
		{"float32", []float32{0, 1}, false},
		{"uint8 raw", []uint8{0, 1}, false},
		{"uint16 raw", []uint16{0, 1}, false},
		{"int8 raw", []int8{0, 1}, false},
		{"int16 raw", []int16{0, 1}, false},
		{"uint8 normalized", []uint8{0, 255}, true},
		{"uint16 normalized", []uint16{0, 65535}, true},
		{"int8 normalized", []int8{0, 127}, true},
		{"int16 normalized", []int16{0, 32767}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := gltf.NewDocument()
			input := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0, 1})
			output := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, tt.data)
			doc.Accessors[output].Normalized = tt.normalize
			doc.Materials = []*gltf.Material{{PBRMetallicRoughness: &gltf.PBRMetallicRoughness{}}}
			doc.Animations = []*gltf.Animation{{
				Samplers: []*gltf.AnimationSampler{{Input: input, Output: output}},
				Channels: []*gltf.AnimationChannel{
					pointerChannel(0, "/materials/0/pbrMetallicRoughness/roughnessFactor"),
				},
			}}
			pointers, err := animationpointer.MaterialAnimations(doc)
			if err != nil {
				t.Fatalf("MaterialAnimations() error = %v", err)
			}
			got, err := animationpointer.Evaluate(doc, pointers[0], 0.5)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}
			if !floatEqual(got.(float64), 0.5) {
				t.Fatalf("Evaluate() = %v, want 0.5", got)
			}
		})
	}
}

func TestMaterialFactorValue(t *testing.T) {
	doc := newDamageDoc()
	pointers, _ := animationpointer.MaterialAnimations(doc)
	roughness := pointers[2]
	if got := animationpointer.MaterialFactorValue(doc, roughness); got != 0.4 {
		t.Fatalf("explicit roughness factor = %v, want 0.4", got)
	}

	// Omitted factors fall back to the glTF defaults.
	doc.Materials[0].PBRMetallicRoughness = &gltf.PBRMetallicRoughness{}
	if got := animationpointer.MaterialFactorValue(doc, roughness); got != 1.0 {
		t.Fatalf("default roughness factor = %v, want 1", got)
	}

	// Defensive nil handling must not panic.
	if got := animationpointer.MaterialFactorValue(nil, roughness); got != nil {
		t.Fatalf("nil document factor = %v, want nil", got)
	}
}

func TestEvaluate_IntegerVec4(t *testing.T) {
	// A normalized unsigned byte VEC4 output must denormalize each channel
	// before LINEAR interpolation.
	doc := gltf.NewDocument()
	input := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0, 1})
	output := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, [][4]uint8{{255, 0, 0, 255}, {0, 0, 255, 255}})
	doc.Accessors[output].Normalized = true
	doc.Materials = []*gltf.Material{{PBRMetallicRoughness: &gltf.PBRMetallicRoughness{}}}
	doc.Animations = []*gltf.Animation{{
		Samplers: []*gltf.AnimationSampler{{Input: input, Output: output}},
		Channels: []*gltf.AnimationChannel{
			pointerChannel(0, "/materials/0/pbrMetallicRoughness/baseColorFactor"),
		},
	}}
	pointers, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	got, err := animationpointer.Evaluate(doc, pointers[0], 0.5)
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	want := [4]float64{0.5, 0, 0.5, 1}
	if !vec4Equal(got.([4]float64), want) {
		t.Fatalf("normalized VEC4 midpoint = %v, want %v", got, want)
	}
}

func TestEvaluate_NormalizedIntegerAccessor(t *testing.T) {
	// Unsigned byte normalized output must be converted to floating point
	// before interpolation, following the glTF animation rules.
	doc := gltf.NewDocument()
	input := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0, 1})
	output := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []uint8{0, 255})
	doc.Accessors[output].Normalized = true
	doc.Materials = []*gltf.Material{{PBRMetallicRoughness: &gltf.PBRMetallicRoughness{MetallicFactor: gltf.Float(0)}}}
	doc.Animations = []*gltf.Animation{{
		Samplers: []*gltf.AnimationSampler{{Input: input, Output: output}},
		Channels: []*gltf.AnimationChannel{
			pointerChannel(0, "/materials/0/pbrMetallicRoughness/metallicFactor"),
		},
	}}
	pointers, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	got, err := animationpointer.Evaluate(doc, pointers[0], 0.5)
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if !floatEqual(got.(float64), 0.5) {
		t.Fatalf("normalized interpolated value = %v, want 0.5", got)
	}
}

func TestFixture_RoundTripJSON(t *testing.T) {
	testRoundTrip(t, "testdata/damage_material.gltf", false)
}

func TestFixture_RoundTripGLB(t *testing.T) {
	testRoundTrip(t, "testdata/damage_material.glb", true)
}

func testRoundTrip(t *testing.T, path string, binary bool) {
	t.Helper()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	doc, err := gltf.Open(path)
	if err != nil {
		t.Fatalf("gltf.Open() error = %v", err)
	}

	// The extension must be decoded into the typed pointer.
	target := doc.Animations[0].Channels[0].Target
	ext, ok := target.Extensions[animationpointer.ExtensionName].(*animationpointer.Pointer)
	if !ok {
		t.Fatalf("extension payload = %T, want *animationpointer.Pointer", target.Extensions[animationpointer.ExtensionName])
	}
	if ext.Pointer != "/materials/0/pbrMetallicRoughness/baseColorFactor" {
		t.Fatalf("pointer = %q", ext.Pointer)
	}

	pointers, err := animationpointer.MaterialAnimations(doc)
	if err != nil {
		t.Fatalf("MaterialAnimations() error = %v", err)
	}
	got, err := animationpointer.Evaluate(doc, pointers[0], 0.5)
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if want := [4]float64{0.5, 0, 0.5, 1}; !vec4Equal(got.([4]float64), want) {
		t.Fatalf("fixture midpoint = %v, want %v", got, want)
	}

	// Re-encode and decode again, then assert the timeline survives the round trip.
	var buf bytes.Buffer
	enc := gltf.NewEncoder(&buf)
	enc.AsBinary = binary
	if err := enc.Encode(doc); err != nil {
		t.Fatalf("Encoder.Encode() error = %v", err)
	}
	roundTripped := new(gltf.Document)
	if err := gltf.NewDecoder(bytes.NewReader(buf.Bytes())).Decode(roundTripped); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	rtPointers, err := animationpointer.MaterialAnimations(roundTripped)
	if err != nil {
		t.Fatalf("round-tripped MaterialAnimations() error = %v", err)
	}
	rtValue, err := animationpointer.Evaluate(roundTripped, rtPointers[0], 0.5)
	if err != nil {
		t.Fatalf("round-tripped Evaluate() error = %v", err)
	}
	if want := [4]float64{0.5, 0, 0.5, 1}; !vec4Equal(rtValue.([4]float64), want) {
		t.Fatalf("round-tripped midpoint = %v, want %v", rtValue, want)
	}

	// The fixed fixture on disk must not have changed.
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !bytes.Equal(original, current) {
		t.Fatalf("fixture %s was modified", filepath.Base(path))
	}
}

func TestFixture_DecodesWithRegisteredExtension(t *testing.T) {
	// Sanity check on the JSON fixture: raw JSON still contains the extension
	// and the typed struct survives a marshal/unmarshal cycle.
	raw, err := os.ReadFile("testdata/damage_material.gltf")
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(raw), animationpointer.ExtensionName) {
		t.Fatal("fixture does not contain KHR_animation_pointer")
	}
	doc := new(gltf.Document)
	if err := gltf.NewDecoder(bytes.NewReader(raw)).Decode(doc); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	channel := doc.Animations[0].Channels[0]
	out, err := json.Marshal(channel.Target)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if !strings.Contains(string(out), `"path":"pointer"`) ||
		!strings.Contains(string(out), "/materials/0/pbrMetallicRoughness/baseColorFactor") {
		t.Fatalf("marshaled target lost pointer data: %s", out)
	}
}
