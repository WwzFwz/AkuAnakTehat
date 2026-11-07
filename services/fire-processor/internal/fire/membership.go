package fire

// include connects an included detection to every linked group, merging them.
func (e *Engine) include(d *Detection, trigger Trigger) error {
	ids := e.linkedGroups(d)
	e.index.add(d)
	var target *Group
	if len(ids) == 0 {
		target = e.createGroup()
	} else {
		target = e.merge(ids, trigger)
	}
	e.join(target, d)
	return e.settle(target, trigger)
}

func (e *Engine) createGroup() *Group {
	g := newGroup(e.nextGroup)
	e.nextGroup++
	e.groups[g.ID] = g
	return g
}

func (e *Engine) join(g *Group, d *Detection) {
	g.Members[d.Key] = d
	d.Group = g.ID
	e.batch.markDetection(d)
}

// merge folds every linked group into one survivor. A fire survives over a group
// that is not yet a fire, and the older fire survives over the younger. An absorbed
// fire keeps its event, marked merged into the survivor.
func (e *Engine) merge(ids []int64, trigger Trigger) *Group {
	survivor := e.groups[ids[0]]
	for _, id := range ids[1:] {
		if e.survives(e.groups[id], survivor) {
			survivor = e.groups[id]
		}
	}
	for _, id := range ids {
		if id != survivor.ID {
			e.absorb(survivor, e.groups[id], trigger)
		}
	}
	return survivor
}

func (e *Engine) survives(candidate, current *Group) bool {
	if (candidate.Ref != "") != (current.Ref != "") {
		return candidate.Ref != ""
	}
	if current.Ref == "" {
		return false
	}
	return olderThan(members(candidate), members(current))
}

func (e *Engine) absorb(survivor, absorbed *Group, trigger Trigger) {
	for _, d := range absorbed.Members {
		e.join(survivor, d)
	}
	absorbed.Members = map[string]*Detection{}
	if absorbed.Ref == "" {
		e.dropGroup(absorbed)
		return
	}
	absorbed.MergedInto = survivor.Ref
	absorbed.Closed = true
	e.touchGroup(absorbed.ID, trigger)
}

// detach removes d from its group and recomputes the group's connected parts.
func (e *Engine) detach(d *Detection, trigger Trigger) error {
	g := e.groups[d.Group]
	e.index.remove(d)
	d.Group = 0
	if g == nil {
		return nil
	}
	delete(g.Members, d.Key)
	return e.split(g, trigger)
}

// split keeps the group's identity on its oldest part that is still a fire; other
// parts become new groups, and a fire with no part left is shrunk or retracted.
func (e *Engine) split(g *Group, trigger Trigger) error {
	parts := components(members(g))
	keep := keeperIndex(parts)
	g.Members = map[string]*Detection{}
	for i, part := range parts {
		target := g
		if i != keep {
			target = e.createGroup()
		}
		for _, d := range part {
			e.join(target, d)
		}
		if err := e.settle(target, trigger); err != nil {
			return err
		}
	}
	if len(parts) == 0 {
		return e.settle(g, trigger)
	}
	return nil
}

func keeperIndex(parts [][]*Detection) int {
	for i, part := range parts {
		if len(part) >= 2 {
			return i
		}
	}
	return 0
}

// settle gives a group its fire identity once it has two members, then marks it
// changed. A group that is not a fire and has no members is removed.
func (e *Engine) settle(g *Group, trigger Trigger) error {
	if g.Ref == "" && len(g.Members) == 0 {
		e.dropGroup(g)
		return nil
	}
	if g.Ref == "" && len(g.Members) >= 2 {
		ref, err := e.uniqueRef(g.sortedKeys())
		if err != nil {
			return err
		}
		g.Ref = ref
		e.batch.refs[ref] = g.ID
	}
	e.touchGroup(g.ID, trigger)
	return nil
}

func (e *Engine) uniqueRef(keys []string) (string, error) {
	for salt := 0; ; salt++ {
		ref := refFor(keys, salt)
		taken, err := e.refTaken(ref)
		if err != nil || !taken {
			return ref, err
		}
	}
}

func (e *Engine) refTaken(ref string) (bool, error) {
	if _, ok := e.batch.refs[ref]; ok {
		return true, nil
	}
	for _, g := range e.groups {
		if g.Ref == ref {
			return true, nil
		}
	}
	return e.loader.RefTaken(ref)
}

func (e *Engine) dropGroup(g *Group) {
	delete(e.groups, g.ID)
	e.batch.dropped[g.ID] = true
	delete(e.batch.groups, g.ID)
}

func (e *Engine) touchGroup(id int64, trigger Trigger) {
	if g, ok := e.groups[id]; ok {
		e.batch.markGroup(g, trigger)
	}
}

func members(g *Group) []*Detection {
	list := make([]*Detection, 0, len(g.Members))
	for _, d := range g.Members {
		list = append(list, d)
	}
	return list
}
