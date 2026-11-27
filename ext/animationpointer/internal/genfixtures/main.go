// Fixture generator for the package tests.
//
//go:build ignore

// Regenerate the fixed KHR_animation_pointer fixtures with:
//
//	go run internal/genfixtures/main.go
//
// It writes a JSON glTF and a binary GLB where a material baseColorFactor
// animates from red to blue, plus STEP-animated metallic and LINEAR-animated
// roughness factors.
package main

import (
	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/ext/animationpointer"
	"github.com/qmuntal/gltf/modeler"
)

func main() {
	doc := gltf.NewDocument()
	doc.ExtensionsUsed = []string{animationpointer.ExtensionName}

	// Keyframe inputs in seconds: 0 and 1.
	input := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, []float32{0, 1})
	// Red at t=0, blue at t=1.
	colorOutput := modeler.WriteAccessor(doc, gltf.TargetArrayBuffer, [][4]float32{
		{1, 0, 0, 1},
		{0, 0, 1, 1},
	})
	// Metallic and roughness factors.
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
			{
				Sampler: 0,
				Target: gltf.AnimationChannelTarget{
					Path: animationpointer.TargetPath,
					Extensions: gltf.Extensions{
						animationpointer.ExtensionName: &animationpointer.Pointer{
							Pointer: "/materials/0/pbrMetallicRoughness/baseColorFactor",
						},
					},
				},
			},
			{
				Sampler: 1,
				Target: gltf.AnimationChannelTarget{
					Path: animationpointer.TargetPath,
					Extensions: gltf.Extensions{
						animationpointer.ExtensionName: &animationpointer.Pointer{
							Pointer: "/materials/0/pbrMetallicRoughness/metallicFactor",
						},
					},
				},
			},
			{
				Sampler: 2,
				Target: gltf.AnimationChannelTarget{
					Path: animationpointer.TargetPath,
					Extensions: gltf.Extensions{
						animationpointer.ExtensionName: &animationpointer.Pointer{
							Pointer: "/materials/0/pbrMetallicRoughness/roughnessFactor",
						},
					},
				},
			},
		},
	}}

	if err := gltf.Save(doc, "testdata/damage_material.gltf"); err != nil {
		panic(err)
	}
	if err := gltf.SaveBinary(doc, "testdata/damage_material.glb"); err != nil {
		panic(err)
	}
}
