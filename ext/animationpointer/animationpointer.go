// Package animationpointer implements the KHR_animation_pointer glTF extension.
//
// KHR_animation_pointer allows an animation channel to target any mutable glTF
// property through a RFC 6901 JSON Pointer instead of being restricted to a
// node's translation, rotation, scale or morph weights.
//
// This implementation only supports the three material factor pointers of the
// PBR metallic-roughness material model:
//
//   - /materials/{i}/pbrMetallicRoughness/baseColorFactor (VEC4)
//   - /materials/{i}/pbrMetallicRoughness/metallicFactor (SCALAR)
//   - /materials/{i}/pbrMetallicRoughness/roughnessFactor (SCALAR)
//
// The extension is parsed and written back verbatim, while [MaterialAnimations]
// evaluates the restricted pointer channels at a given time using the sampler
// STEP and LINEAR interpolations. The original material is never modified.
package animationpointer

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/modeler"
)

const (
	// ExtensionName defines the KHR_animation_pointer unique key.
	ExtensionName = "KHR_animation_pointer"

	// TargetPath is the value that animation.channel.target.path must take
	// when the channel is driven by KHR_animation_pointer.
	TargetPath gltf.TRSProperty = "pointer"
)

// MaterialFactor identifies one of the animatable PBR metallic-roughness factors.
type MaterialFactor uint8

const (
	// BaseColorFactor targets /materials/{i}/pbrMetallicRoughness/baseColorFactor.
	BaseColorFactor MaterialFactor = iota
	// MetallicFactor targets /materials/{i}/pbrMetallicRoughness/metallicFactor.
	MetallicFactor
	// RoughnessFactor targets /materials/{i}/pbrMetallicRoughness/roughnessFactor.
	RoughnessFactor
)

func init() {
	gltf.RegisterExtension(ExtensionName, Unmarshal)
}

// Unmarshal decodes the json data into the correct type.
func Unmarshal(data []byte) (any, error) {
	p := new(Pointer)
	err := json.Unmarshal(data, p)
	return p, err
}

// Pointer is the payload of the KHR_animation_pointer extension.
// It is stored in the extensions map of an [gltf.AnimationChannelTarget].
type Pointer struct {
	// Pointer is a RFC 6901 JSON Pointer referencing the animated property.
	Pointer string `json:"pointer"`
}

// UnmarshalJSON unmarshals the extension rejecting unknown properties.
func (p *Pointer) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	value, ok := raw["pointer"]
	if !ok {
		return errors.New("gltf: KHR_animation_pointer.pointer is required")
	}
	if len(raw) != 1 {
		return errors.New("gltf: KHR_animation_pointer only defines the pointer property")
	}
	if err := json.Unmarshal(value, &p.Pointer); err != nil {
		return err
	}
	return nil
}

// MarshalJSON marshals the extension.
func (p *Pointer) MarshalJSON() ([]byte, error) {
	type alias Pointer
	return json.Marshal((*alias)(p))
}

// MaterialPointer describes a validated KHR_animation_pointer channel that
// targets a PBR metallic-roughness material factor.
type MaterialPointer struct {
	// Animation is the index of the animation containing the channel.
	Animation int
	// Channel is the index of the channel within the animation.
	Channel int
	// Material is the index of the targeted material.
	Material int
	// Factor is the targeted material factor.
	Factor MaterialFactor
	// Interpolation is the sampler interpolation, restricted to STEP and LINEAR.
	Interpolation gltf.Interpolation
}

// MaterialAnimations returns the restricted material factor pointer channels
// found in doc, validated against the KHR_animation_pointer specification.
//
// Channels without the extension, including ordinary node animation channels,
// are ignored and left untouched. An error is returned for every spec or
// support violation: malformed JSON pointers, pointers that do not resolve to
// one of the three supported material factors, undefined target properties,
// wrong output accessor types, unsupported interpolations or two channels of
// the same animation targeting the same property.
func MaterialAnimations(doc *gltf.Document) ([]MaterialPointer, error) {
	if doc == nil {
		return nil, errors.New("gltf: document is nil")
	}
	var pointers []MaterialPointer
	for ai, anim := range doc.Animations {
		if anim == nil {
			continue
		}
		targets := make(map[string]struct{}, len(anim.Channels))
		for ci, channel := range anim.Channels {
			if channel == nil {
				continue
			}
			mp, isPointer, err := parseChannel(doc, ai, ci, anim, channel)
			if err != nil {
				return nil, err
			}
			if !isPointer {
				continue
			}
			key := fmt.Sprintf("/materials/%d/pbrMetallicRoughness/%s", mp.Material, factorName(mp.Factor))
			if _, ok := targets[key]; ok {
				return nil, fmt.Errorf("gltf: KHR_animation_pointer target %s is animated more than once in animation %d", key, ai)
			}
			targets[key] = struct{}{}
			pointers = append(pointers, mp)
		}
	}
	return pointers, nil
}

func parseChannel(doc *gltf.Document, ai, ci int, anim *gltf.Animation, channel *gltf.AnimationChannel) (MaterialPointer, bool, error) {
	ext, ok := channel.Target.Extensions[ExtensionName]
	if !ok {
		// Ordinary node animation channel: keep it untouched.
		return MaterialPointer{}, false, nil
	}
	p, ok := ext.(*Pointer)
	if !ok {
		return MaterialPointer{}, false, fmt.Errorf("gltf: KHR_animation_pointer channel at animation %d channel %d has an invalid extension payload", ai, ci)
	}
	if channel.Target.Path != TargetPath {
		return MaterialPointer{}, false, fmt.Errorf("gltf: KHR_animation_pointer channel at animation %d channel %d must use path %q", ai, ci, TargetPath)
	}
	if channel.Target.Node != nil {
		return MaterialPointer{}, false, fmt.Errorf("gltf: KHR_animation_pointer channel at animation %d channel %d must not set node", ai, ci)
	}

	materialIndex, factor, err := parseMaterialPointer(doc, p.Pointer)
	if err != nil {
		return MaterialPointer{}, false, err
	}

	if channel.Sampler < 0 || channel.Sampler >= len(anim.Samplers) {
		return MaterialPointer{}, false, fmt.Errorf("gltf: KHR_animation_pointer channel at animation %d channel %d references an invalid sampler", ai, ci)
	}
	sampler := anim.Samplers[channel.Sampler]
	if sampler == nil {
		return MaterialPointer{}, false, fmt.Errorf("gltf: KHR_animation_pointer channel at animation %d channel %d references a nil sampler", ai, ci)
	}
	if sampler.Interpolation == gltf.InterpolationCubicSpline {
		return MaterialPointer{}, false, fmt.Errorf("gltf: KHR_animation_pointer material factors do not support CUBICSPLINE interpolation")
	}
	if err := validateSamplerAccessors(doc, factor, sampler); err != nil {
		return MaterialPointer{}, false, err
	}

	return MaterialPointer{
		Animation:     ai,
		Channel:       ci,
		Material:      materialIndex,
		Factor:        factor,
		Interpolation: sampler.Interpolation,
	}, true, nil
}

func validateSamplerAccessors(doc *gltf.Document, factor MaterialFactor, sampler *gltf.AnimationSampler) error {
	if sampler.Input < 0 || sampler.Input >= len(doc.Accessors) {
		return errors.New("gltf: KHR_animation_pointer sampler references an invalid input accessor")
	}
	if sampler.Output < 0 || sampler.Output >= len(doc.Accessors) {
		return errors.New("gltf: KHR_animation_pointer sampler references an invalid output accessor")
	}
	input := doc.Accessors[sampler.Input]
	output := doc.Accessors[sampler.Output]
	if input == nil || output == nil {
		return errors.New("gltf: KHR_animation_pointer sampler references a nil accessor")
	}
	if input.Type != gltf.AccessorScalar {
		return fmt.Errorf("gltf: KHR_animation_pointer input accessor must be SCALAR, got %s", input.Type)
	}
	wantType := gltf.AccessorScalar
	if factor == BaseColorFactor {
		wantType = gltf.AccessorVec4
	}
	if output.Type != wantType {
		return fmt.Errorf("gltf: KHR_animation_pointer output accessor must be %s, got %s", wantType, output.Type)
	}
	if output.Count != input.Count {
		return fmt.Errorf("gltf: KHR_animation_pointer output accessor count %d does not match input count %d", output.Count, input.Count)
	}
	if input.Count < 1 {
		return errors.New("gltf: KHR_animation_pointer sampler must have at least one keyframe")
	}
	return nil
}

// parseMaterialPointer resolves pointer against doc and returns the targeted
// material index and factor. The target must be defined: explicitly present in
// the asset or having a glTF default with its enclosing object present.
func parseMaterialPointer(doc *gltf.Document, pointer string) (int, MaterialFactor, error) {
	tokens, err := parseJSONPointer(pointer)
	if err != nil {
		return 0, 0, err
	}
	if len(tokens) != 4 || tokens[0] != "materials" || tokens[2] != "pbrMetallicRoughness" {
		return 0, 0, fmt.Errorf("gltf: unsupported KHR_animation_pointer target %q: only PBR metallic-roughness material factors are supported", pointer)
	}
	materialIndex, err := strconv.Atoi(tokens[1])
	if err != nil || materialIndex < 0 || materialIndex >= len(doc.Materials) {
		return 0, 0, fmt.Errorf("gltf: KHR_animation_pointer %q references an invalid material", pointer)
	}
	material := doc.Materials[materialIndex]
	if material == nil {
		return 0, 0, fmt.Errorf("gltf: KHR_animation_pointer %q references a nil material", pointer)
	}
	var factor MaterialFactor
	switch tokens[3] {
	case "baseColorFactor":
		factor = BaseColorFactor
	case "metallicFactor":
		factor = MetallicFactor
	case "roughnessFactor":
		factor = RoughnessFactor
	default:
		return 0, 0, fmt.Errorf("gltf: unsupported KHR_animation_pointer target %q: only baseColorFactor, metallicFactor and roughnessFactor are supported", pointer)
	}
	// The enclosing pbrMetallicRoughness object must exist; the factor itself
	// may be omitted as long as it has a glTF-defined default value.
	if material.PBRMetallicRoughness == nil {
		return 0, 0, fmt.Errorf("gltf: KHR_animation_pointer %q targets an undefined property: pbrMetallicRoughness is missing", pointer)
	}
	return materialIndex, factor, nil
}

// parseJSONPointer implements the reference token parsing of RFC 6901.
func parseJSONPointer(pointer string) ([]string, error) {
	if pointer == "" {
		return nil, errors.New("gltf: KHR_animation_pointer pointer must not be empty")
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("gltf: malformed KHR_animation_pointer JSON Pointer %q", pointer)
	}
	parts := strings.Split(pointer, "/")[1:]
	tokens := make([]string, len(parts))
	for i, part := range parts {
		token, err := decodeReferenceToken(part)
		if err != nil {
			return nil, err
		}
		tokens[i] = token
	}
	return tokens, nil
}

func decodeReferenceToken(token string) (string, error) {
	if strings.Contains(token, "~") {
		var b strings.Builder
		for i := 0; i < len(token); i++ {
			if token[i] != '~' {
				b.WriteByte(token[i])
				continue
			}
			if i+1 >= len(token) {
				return "", fmt.Errorf("gltf: malformed KHR_animation_pointer JSON Pointer token %q", token)
			}
			switch token[i+1] {
			case '0':
				b.WriteByte('~')
			case '1':
				b.WriteByte('/')
			default:
				return "", fmt.Errorf("gltf: malformed KHR_animation_pointer JSON Pointer token %q", token)
			}
			i++
		}
		return b.String(), nil
	}
	return token, nil
}

func factorName(factor MaterialFactor) string {
	switch factor {
	case BaseColorFactor:
		return "baseColorFactor"
	case MetallicFactor:
		return "metallicFactor"
	case RoughnessFactor:
		return "roughnessFactor"
	default:
		return "unknown"
	}
}

// Evaluate evaluates the material factor animation referenced by mp at the
// given time in seconds and returns the interpolated value.
//
// baseColorFactor channels return [4]float64 values while metallicFactor and
// roughnessFactor channels return float64. STEP channels hold the previous
// keyframe value and LINEAR channels interpolate between the surrounding
// keyframes. Times outside the keyframe range clamp to the first or last
// keyframe. The original material is never modified.
func Evaluate(doc *gltf.Document, mp MaterialPointer, t float64) (any, error) {
	if doc == nil {
		return nil, errors.New("gltf: document is nil")
	}
	if mp.Animation < 0 || mp.Animation >= len(doc.Animations) {
		return nil, errors.New("gltf: KHR_animation_pointer references an invalid animation")
	}
	anim := doc.Animations[mp.Animation]
	if anim == nil || mp.Channel < 0 || mp.Channel >= len(anim.Channels) {
		return nil, errors.New("gltf: KHR_animation_pointer references an invalid channel")
	}
	channel := anim.Channels[mp.Channel]
	if channel == nil || channel.Sampler < 0 || channel.Sampler >= len(anim.Samplers) || anim.Samplers[channel.Sampler] == nil {
		return nil, errors.New("gltf: KHR_animation_pointer references an invalid sampler")
	}
	sampler := anim.Samplers[channel.Sampler]
	if sampler.Input < 0 || sampler.Input >= len(doc.Accessors) ||
		sampler.Output < 0 || sampler.Output >= len(doc.Accessors) {
		return nil, errors.New("gltf: KHR_animation_pointer references an invalid accessor")
	}
	times, err := readFloatAccessor(doc, sampler.Input)
	if err != nil {
		return nil, err
	}
	if len(times) == 0 {
		return nil, errors.New("gltf: KHR_animation_pointer sampler has no keyframes")
	}
	index := keyframeIndex(times, t)
	if mp.Interpolation == gltf.InterpolationStep {
		return readOutputValue(doc, sampler.Output, index)
	}
	first, err := readOutputValue(doc, sampler.Output, index)
	if err != nil {
		return nil, err
	}
	// Clamp at both ends of the keyframe range: outside the range the value
	// is constant, interpolating with an out-of-range alpha would overshoot.
	if index == len(times)-1 || t <= times[0] || times[index] == times[index+1] {
		return first, nil
	}
	second, err := readOutputValue(doc, sampler.Output, index+1)
	if err != nil {
		return nil, err
	}
	alpha := (t - times[index]) / (times[index+1] - times[index])
	switch v := first.(type) {
	case float64:
		return v + alpha*(second.(float64)-v), nil
	case [4]float64:
		w := second.([4]float64)
		return [4]float64{
			v[0] + alpha*(w[0]-v[0]),
			v[1] + alpha*(w[1]-v[1]),
			v[2] + alpha*(w[2]-v[2]),
			v[3] + alpha*(w[3]-v[3]),
		}, nil
	default:
		return nil, fmt.Errorf("gltf: unsupported KHR_animation_pointer output type %T", first)
	}
}

// keyframeIndex returns the index of the keyframe that is active at t:
// the greatest index whose time is not greater than t, clamped at both ends.
func keyframeIndex(times []float64, t float64) int {
	if t <= times[0] {
		return 0
	}
	last := len(times) - 1
	if t >= times[last] {
		return last
	}
	lo, hi := 0, last
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if times[mid] <= t {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

func readOutputValue(doc *gltf.Document, accessorIndex, element int) (any, error) {
	acr := doc.Accessors[accessorIndex]
	data, err := modeler.ReadAccessor(doc, acr, nil)
	if err != nil {
		return nil, err
	}
	switch values := data.(type) {
	case []float32:
		return float64(values[element]), nil
	case [][4]float32:
		v := values[element]
		return [4]float64{float64(v[0]), float64(v[1]), float64(v[2]), float64(v[3])}, nil
	case []uint8:
		return componentToFloat(acr, float64(values[element])), nil
	case [][4]uint8:
		v := values[element]
		return [4]float64{
			componentToFloat(acr, float64(v[0])),
			componentToFloat(acr, float64(v[1])),
			componentToFloat(acr, float64(v[2])),
			componentToFloat(acr, float64(v[3])),
		}, nil
	case []uint16:
		return componentToFloat(acr, float64(values[element])), nil
	case [][4]uint16:
		v := values[element]
		return [4]float64{
			componentToFloat(acr, float64(v[0])),
			componentToFloat(acr, float64(v[1])),
			componentToFloat(acr, float64(v[2])),
			componentToFloat(acr, float64(v[3])),
		}, nil
	case []int8:
		return componentToFloat(acr, float64(values[element])), nil
	case [][4]int8:
		v := values[element]
		return [4]float64{
			componentToFloat(acr, float64(v[0])),
			componentToFloat(acr, float64(v[1])),
			componentToFloat(acr, float64(v[2])),
			componentToFloat(acr, float64(v[3])),
		}, nil
	case []int16:
		return componentToFloat(acr, float64(values[element])), nil
	case [][4]int16:
		v := values[element]
		return [4]float64{
			componentToFloat(acr, float64(v[0])),
			componentToFloat(acr, float64(v[1])),
			componentToFloat(acr, float64(v[2])),
			componentToFloat(acr, float64(v[3])),
		}, nil
	default:
		return nil, fmt.Errorf("gltf: unsupported KHR_animation_pointer accessor component type %T", data)
	}
}

func componentToFloat(acr *gltf.Accessor, v float64) float64 {
	if !acr.Normalized {
		return v
	}
	switch acr.ComponentType {
	case gltf.ComponentUbyte:
		return v / 255
	case gltf.ComponentUshort:
		return v / 65535
	case gltf.ComponentByte:
		return math.Max(v/127, -1)
	case gltf.ComponentShort:
		return math.Max(v/32767, -1)
	default:
		return v
	}
}

func readFloatAccessor(doc *gltf.Document, accessorIndex int) ([]float64, error) {
	acr := doc.Accessors[accessorIndex]
	if acr == nil {
		return nil, errors.New("gltf: KHR_animation_pointer references a nil accessor")
	}
	data, err := modeler.ReadAccessor(doc, acr, nil)
	if err != nil {
		return nil, err
	}
	switch values := data.(type) {
	case []float32:
		out := make([]float64, len(values))
		for i, v := range values {
			out[i] = float64(v)
		}
		return out, nil
	case []uint8:
		out := make([]float64, len(values))
		for i, v := range values {
			out[i] = componentToFloat(acr, float64(v))
		}
		return out, nil
	case []uint16:
		out := make([]float64, len(values))
		for i, v := range values {
			out[i] = componentToFloat(acr, float64(v))
		}
		return out, nil
	case []int8:
		out := make([]float64, len(values))
		for i, v := range values {
			out[i] = componentToFloat(acr, float64(v))
		}
		return out, nil
	case []int16:
		out := make([]float64, len(values))
		for i, v := range values {
			out[i] = componentToFloat(acr, float64(v))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("gltf: unsupported KHR_animation_pointer input accessor component type %T", data)
	}
}

// MaterialFactorValue returns the current value of the factor targeted by mp
// on its material, applying the glTF default values when the property is not
// explicitly defined. The document is not modified.
func MaterialFactorValue(doc *gltf.Document, mp MaterialPointer) any {
	if doc == nil || mp.Material < 0 || mp.Material >= len(doc.Materials) ||
		doc.Materials[mp.Material] == nil || doc.Materials[mp.Material].PBRMetallicRoughness == nil {
		return nil
	}
	pbr := doc.Materials[mp.Material].PBRMetallicRoughness
	switch mp.Factor {
	case BaseColorFactor:
		if pbr.BaseColorFactor != nil {
			return *pbr.BaseColorFactor
		}
		return [4]float64{1, 1, 1, 1}
	case MetallicFactor:
		if pbr.MetallicFactor != nil {
			return *pbr.MetallicFactor
		}
		return 1.0
	case RoughnessFactor:
		if pbr.RoughnessFactor != nil {
			return *pbr.RoughnessFactor
		}
		return 1.0
	default:
		return nil
	}
}
