package benchkeel

import (
	"errors"
	"math"
	"sort"
)

const maxFlameNodes = 32_000

type Frame struct {
	Name       string   `json:"name"`
	Before     uint64   `json:"baseline_inclusive_ns"`
	After      uint64   `json:"candidate_inclusive_ns"`
	BeforeSelf uint64   `json:"baseline_self_ns"`
	AfterSelf  uint64   `json:"candidate_self_ns"`
	Children   []*Frame `json:"children,omitempty"`
}

type Flame struct {
	Root  *Frame `json:"root"`
	Nodes int    `json:"nodes"`
}

type trailNode struct {
	frame    *Frame
	children map[string]*trailNode
}

func BuildFlame(left, right []Stack) (*Flame, error) {
	root := &trailNode{frame: &Frame{Name: "All sampled CPU"}}
	count := 1
	for i, stacks := range [][]Stack{left, right} {
		if len(stacks) == 0 || len(stacks) > maxProfileEntries {
			return nil, errors.New("expected bounded profiles on both sides")
		}
		totalFrames := 0
		for _, stack := range stacks {
			if len(stack.Frames) == 0 || len(stack.Frames) > maxStackDepth || stack.Nanos == 0 {
				return nil, errors.New("invalid CPU stack")
			}
			totalFrames += len(stack.Frames)
			if totalFrames > maxStackFrames || !root.frame.weight(i, stack.Nanos, false) {
				return nil, errors.New("frame or CPU weight limit exceeded")
			}
			node := root
			for _, name := range stack.Frames {
				if name == "" || !printable(name, 1024) {
					return nil, errors.New("invalid frame name")
				}
				child := node.children[name]
				if child == nil {
					if count == maxFlameNodes {
						return nil, errors.New("differential tree exceeds 32000 nodes")
					}
					if node.children == nil {
						node.children = make(map[string]*trailNode)
					}
					child = &trailNode{frame: &Frame{Name: name}}
					node.children[name] = child
					count++
				}
				node = child
				if !node.frame.weight(i, stack.Nanos, false) {
					return nil, errors.New("frame CPU weight overflow")
				}
			}
			if !node.frame.weight(i, stack.Nanos, true) {
				return nil, errors.New("self CPU weight overflow")
			}
		}
	}
	root.finish()
	return &Flame{Root: root.frame, Nodes: count}, nil
}

func (f *Frame) weight(side int, n uint64, self bool) bool {
	target := &f.Before
	if side == 0 && self {
		target = &f.BeforeSelf
	}
	if side == 1 && !self {
		target = &f.After
	}
	if side == 1 && self {
		target = &f.AfterSelf
	}
	if n > math.MaxUint64-*target {
		return false
	}
	*target += n
	return true
}

func (node *trailNode) finish() {
	for _, child := range node.children {
		child.finish()
		node.frame.Children = append(node.frame.Children, child.frame)
	}
	sort.Slice(node.frame.Children, func(i, j int) bool {
		return node.frame.Children[i].Name < node.frame.Children[j].Name
	})
}
