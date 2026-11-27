package modeler

import (
	"errors"
	"fmt"
	"math"

	"github.com/qmuntal/gltf"
)

// DefaultVertexCacheCapacity is the LRU vertex cache capacity used by
// OptimizeLocality when LocalityOptions.CacheCapacity is not positive.
// Sixteen matches the post-transform vertex cache size of common GPUs.
const DefaultVertexCacheCapacity = 16

// VertexCacheMisses simulates a fixed-capacity LRU vertex cache over the
// vertex references of indices, in order, and returns the number of cache
// misses. It is a pure function: same inputs always produce the same
// result, so it can be used as a reproducible locality metric.
//
// A capacity of zero or less models the absence of a cache: every vertex
// reference is a miss and the result is len(indices).
func VertexCacheMisses(indices []uint32, capacity int) int {
	if capacity <= 0 {
		return len(indices)
	}
	// cache holds the currently cached vertices, most recently used first.
	cache := make([]uint32, 0, capacity)
	var misses int
next:
	for _, v := range indices {
		for i, c := range cache {
			if c == v {
				copy(cache[1:i+1], cache[:i])
				cache[0] = v
				continue next
			}
		}
		misses++
		if len(cache) == capacity {
			cache = cache[:capacity-1]
		}
		cache = append(cache, 0)
		copy(cache[1:], cache[:len(cache)-1])
		cache[0] = v
	}
	return misses
}

// OptimizeTriangleIndices returns a copy of indices with its triangles
// reordered to improve vertex cache locality for a post-transform vertex
// cache of cacheCapacity entries; a non-positive capacity selects
// DefaultVertexCacheCapacity. Triangles are moved as atomic units: the
// three indices of every output triangle are an exact copy of an input
// triangle, in the same order, so winding, degenerate faces and the
// rendered geometry are preserved. Vertex attributes are not involved:
// index values are treated as opaque vertex identifiers, so out-of-range
// references are preserved unchanged.
//
// The reordering is a deterministic variant of Tom Forsyth's linear
// speed vertex cache optimisation: every vertex scores from its position
// in the simulated LRU cache plus a boost for its remaining valence, and
// at every step the un-emitted triangle with the highest score (the sum
// of its vertex scores) is emitted, with ties broken by the lowest
// original triangle index. Disconnected components are seeded by the
// lowest remaining original triangle index. It runs in O(n) time and
// memory for bounded-valence meshes, so it is suitable for very large
// meshes.
//
// It returns an error if len(indices) is not a multiple of 3.
func OptimizeTriangleIndices(indices []uint32, cacheCapacity int) ([]uint32, error) {
	if len(indices)%3 != 0 {
		return nil, fmt.Errorf("gltf: indices count %d is not a multiple of 3", len(indices))
	}
	if cacheCapacity <= 0 {
		cacheCapacity = DefaultVertexCacheCapacity
	}
	triangles := len(indices) / 3
	out := make([]uint32, 0, len(indices))
	if triangles <= 1 {
		return append(out, indices...), nil
	}
	// Remap the vertex identifiers to dense ids so the per-vertex state
	// lives in slices, however sparse the original identifiers are.
	dense := make([]int, len(indices))
	vertexID := make(map[uint32]int, triangles)
	for i, v := range indices {
		id, ok := vertexID[v]
		if !ok {
			id = len(vertexID)
			vertexID[v] = id
		}
		dense[i] = id
	}
	vertices := len(vertexID)
	// trianglesOf lists the triangles referencing every vertex, in
	// increasing triangle order, keeping the traversal deterministic.
	trianglesOf := make([][]int, vertices)
	valence := make([]int, vertices)
	for t := 0; t < triangles; t++ {
		for k := 0; k < 3; k++ {
			v := dense[3*t+k]
			trianglesOf[v] = append(trianglesOf[v], t)
			valence[v]++
		}
	}
	vertexScore := make([]float64, vertices)
	for v := 0; v < vertices; v++ {
		vertexScore[v] = scoreVertex(-1, valence[v], cacheCapacity)
	}
	triangleScore := make([]float64, triangles)
	for t := 0; t < triangles; t++ {
		triangleScore[t] = vertexScore[dense[3*t]] + vertexScore[dense[3*t+1]] + vertexScore[dense[3*t+2]]
	}
	// Simulated LRU vertex cache of dense vertex ids, most recently
	// used first.
	cache := make([]int, 0, cacheCapacity)
	cachePos := make([]int, vertices)
	for v := range cachePos {
		cachePos[v] = -1
	}
	emitted := make([]bool, triangles)
	seed := 0
	for len(out) < len(indices) {
		// Pick the highest scored un-emitted triangle adjacent to a
		// cached vertex. Lists are compacted in place as emitted
		// triangles are found, so every entry is scanned a bounded
		// number of times.
		best, bestScore := -1, 0.0
		for _, v := range cache {
			list := trianglesOf[v]
			w := 0
			for _, t := range list {
				if emitted[t] {
					continue
				}
				list[w] = t
				w++
				if s := triangleScore[t]; best < 0 || s > bestScore || (s == bestScore && t < best) {
					best, bestScore = t, s
				}
			}
			trianglesOf[v] = list[:w]
		}
		if best < 0 {
			// No triangle touches the cache: seed the next
			// disconnected component with its lowest triangle index.
			for emitted[seed] {
				seed++
			}
			best = seed
		}
		t := best
		emitted[t] = true
		base := 3 * t
		out = append(out, indices[base], indices[base+1], indices[base+2])
		// Push the triangle vertices into the simulated cache.
		for k := 0; k < 3; k++ {
			v := dense[base+k]
			valence[v]--
			if p := cachePos[v]; p >= 0 {
				copy(cache[1:p+1], cache[:p])
			} else {
				if len(cache) == cacheCapacity {
					cachePos[cache[cacheCapacity-1]] = -1
					cache = cache[:cacheCapacity-1]
				}
				cache = append(cache, 0)
				copy(cache[1:], cache[:len(cache)-1])
			}
			cache[0] = v
			// Positions shift on every push; keep them in sync so
			// the next push of an already cached vertex (e.g. the
			// other vertices of this same triangle) sees them.
			for i, c := range cache {
				cachePos[c] = i
			}
		}
		// Rescore the cached vertices and the triangles they touch.
		for i, v := range cache {
			vertexScore[v] = scoreVertex(i, valence[v], cacheCapacity)
		}
		for _, v := range cache {
			for _, t := range trianglesOf[v] {
				triangleScore[t] = vertexScore[dense[3*t]] + vertexScore[dense[3*t+1]] + vertexScore[dense[3*t+2]]
			}
		}
	}
	return out, nil
}

// Forsyth's vertex cache optimisation scoring constants.
const (
	cacheDecayPower   = 1.5
	lastTriangleScore = 0.75
	valenceBoostScale = 2.0
	valenceBoostPower = 0.5
)

// scoreVertex scores a vertex from its position in the simulated LRU
// cache (-1 when not cached) and its remaining valence, following Tom
// Forsyth's "Linear-Speed Vertex Cache Optimisation".
func scoreVertex(cachePos, valence, cacheCapacity int) float64 {
	var cacheScore float64
	switch {
	case cachePos < 0:
	case cachePos < 3:
		cacheScore = lastTriangleScore
	default:
		// cachePos >= 3 implies cacheCapacity > 3.
		s := 1 - float64(cachePos-3)/float64(cacheCapacity-3)
		cacheScore = math.Pow(s, cacheDecayPower)
	}
	var valenceBoost float64
	if valence > 0 {
		valenceBoost = valenceBoostScale * math.Pow(float64(valence), -valenceBoostPower)
	}
	return cacheScore + valenceBoost
}

// LocalityOptions configures OptimizeLocality.
type LocalityOptions struct {
	// CacheCapacity is the capacity of the simulated LRU vertex cache
	// used for the reported miss metrics. If not positive,
	// DefaultVertexCacheCapacity is used.
	CacheCapacity int
	// Disable turns the reordering off: the document is left untouched
	// and the report describes the original triangle order, so a
	// non-optimized output can still be produced and measured.
	Disable bool
}

// LocalityReport summarizes an OptimizeLocality call.
type LocalityReport struct {
	// CacheCapacity is the LRU vertex cache capacity the metrics were
	// computed with.
	CacheCapacity int
	// Primitives is the number of indexed TRIANGLES primitives processed.
	Primitives int
	// Triangles is the total number of triangles processed.
	Triangles int
	// MissesBefore is the total simulated vertex cache misses of the
	// original triangle order.
	MissesBefore int
	// MissesAfter is the total simulated vertex cache misses of the
	// written triangle order. It equals MissesBefore when the
	// optimization is disabled.
	MissesAfter int
}

// OptimizeLocality reorders the triangles of every indexed TRIANGLES
// primitive in doc to improve vertex cache locality, writing a new
// indices accessor per optimized primitive and repointing the primitive
// to it. Vertex attributes, triangle contents, winding, materials and
// all other primitives are left untouched, and the index component type
// (UNSIGNED_BYTE, UNSIGNED_SHORT or UNSIGNED_INT) of every rewritten
// accessor is preserved, so the document stays valid and can be saved
// and re-read as JSON or GLB.
//
// Primitives without indices are skipped: reordering them would require
// rewriting the vertex attributes, which is out of scope. Empty meshes
// and empty index accessors are no-ops. Index values are treated as
// opaque vertex identifiers, so references beyond the vertex count are
// preserved as-is. If an indices accessor cannot be read or its count is
// not a multiple of 3, an error is returned and the document is left
// unmodified.
//
// The returned report contains a reproducible fixed-capacity LRU cache
// miss metric for the orders before and after the rewrite. With
// LocalityOptions.Disable set, the document is not modified and the
// report describes the original order.
func OptimizeLocality(doc *gltf.Document, opts *LocalityOptions) (*LocalityReport, error) {
	if doc == nil {
		return nil, errors.New("gltf: document is nil")
	}
	var o LocalityOptions
	if opts != nil {
		o = *opts
	}
	capacity := o.CacheCapacity
	if capacity <= 0 {
		capacity = DefaultVertexCacheCapacity
	}
	report := &LocalityReport{CacheCapacity: capacity}

	type pending struct {
		prim *gltf.Primitive
		acr  *gltf.Accessor
		data any
	}
	var pendings []pending
	// First pass: read and reorder. The document is only mutated once
	// every primitive has been processed successfully.
	for _, mesh := range doc.Meshes {
		if mesh == nil {
			continue
		}
		for _, prim := range mesh.Primitives {
			if prim == nil || prim.Mode != gltf.PrimitiveTriangles || prim.Indices == nil {
				continue
			}
			if *prim.Indices < 0 || *prim.Indices >= len(doc.Accessors) {
				return nil, errors.New("gltf: indices accessor index overflows")
			}
			acr := doc.Accessors[*prim.Indices]
			if acr == nil {
				return nil, errors.New("gltf: accessor is nil")
			}
			indices, err := ReadIndices(doc, acr, nil)
			if err != nil {
				return nil, err
			}
			if len(indices)%3 != 0 {
				return nil, fmt.Errorf("gltf: indices count %d is not a multiple of 3", len(indices))
			}
			if len(indices) == 0 {
				continue
			}
			report.Primitives++
			report.Triangles += len(indices) / 3
			misses := VertexCacheMisses(indices, capacity)
			report.MissesBefore += misses
			if o.Disable {
				report.MissesAfter += misses
				continue
			}
			reordered, err := OptimizeTriangleIndices(indices, capacity)
			if err != nil {
				return nil, err
			}
			report.MissesAfter += VertexCacheMisses(reordered, capacity)
			// Preserve the original component type.
			var data any
			switch acr.ComponentType {
			case gltf.ComponentUbyte:
				d := make([]uint8, len(reordered))
				for i, v := range reordered {
					d[i] = uint8(v)
				}
				data = d
			case gltf.ComponentUshort:
				d := make([]uint16, len(reordered))
				for i, v := range reordered {
					d[i] = uint16(v)
				}
				data = d
			case gltf.ComponentUint:
				data = reordered
			default:
				return nil, errComponentType(acr.ComponentType)
			}
			pendings = append(pendings, pending{prim: prim, acr: acr, data: data})
		}
	}
	// Second pass: write the reordered indices back as new accessors.
	for _, p := range pendings {
		index := WriteAccessor(doc, gltf.TargetElementArrayBuffer, p.data)
		doc.Accessors[index].Name = p.acr.Name
		p.prim.Indices = gltf.Index(index)
	}
	return report, nil
}
