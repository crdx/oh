package fit

import (
	"cmp"
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/width"
)

type share struct {
	Part

	text        string
	reservation int
}

func Share(columns int, gap int, parts ...Part) []string {
	shares := make([]*share, len(parts))
	for index, part := range parts {
		shares[index] = &share{Part: part}
	}
	divide(columns, gap, shares)

	texts := make([]string, len(shares))
	for index, one := range shares {
		texts[index] = one.text
		if columns <= 0 {
			texts[index] = one.Text
		}
	}
	return texts
}

func divide(columns int, gap int, shares []*share) {
	if columns <= 0 {
		return
	}

	order := slices.DeleteFunc(slices.Clone(shares), func(one *share) bool { return !one.Fills && width.Of(one.Text) == 0 })
	slices.SortStableFunc(order, func(first *share, second *share) int { return cmp.Compare(first.Yields, second.Yields) })

	spare := columns + gap
	for _, one := range order {
		if one.IsEssential {
			one.reservation = min(one.measureLeast()+gap, spare)
			spare -= one.reservation
		}
	}

	var filler *share
	for position, one := range order {
		spare += one.reservation
		if one.isWhole() && spare < one.measureWholeEquals(order, gap) {
			continue
		}
		room := one.measureRoom(order[position+1:], spare, gap)
		one.text = one.draw(room)
		if one.Fills && room > 0 {
			filler = one
		}
		if one.text != "" || one == filler {
			spare -= width.Of(one.text) + gap
		}
	}

	if filler != nil {
		filler.text += strings.Repeat(" ", max(spare, 0))
	}
}

func (self *share) measureWholeEquals(others []*share, gap int) int {
	columns := 0
	for _, other := range others {
		if other.isWhole() && other.Yields == self.Yields && other.text == "" {
			columns += other.measureLeast() + gap
		}
	}
	return columns
}

func (self *share) measureRoom(later []*share, spare int, gap int) int {
	sharers := 1
	total := spare
	demand := 0
	for _, other := range later {
		if self.Yields == other.Yields && self.Least > 0 && other.Least > 0 {
			sharers++
			total += other.reservation
			demand += width.Of(other.Text) + gap
		}
	}
	return min(spare, max(total/sharers, total-demand)) - gap
}

func (self *share) draw(room int) string {
	if room <= 0 || room < self.measureLeast() && !self.IsEssential {
		return ""
	}
	text := self.Text
	for _, shorter := range self.Shorter {
		if width.Of(text) <= room {
			break
		}
		text = shorter
	}
	text = width.Elide(text, room)
	if self.Fills {
		return text + strings.Repeat(" ", max(min(self.Least, room)-width.Of(text), 0))
	}
	return text
}

func (self *share) isWhole() bool {
	return self.Least == 0 && !self.IsEssential && !self.Fills
}

func (self *share) measureLeast() int {
	shortest := self.Text
	if len(self.Shorter) > 0 {
		shortest = self.Shorter[len(self.Shorter)-1]
	}

	switch {
	case self.Least == 0:
		return width.Of(shortest)
	case self.Fills:
		return self.Least
	default:
		return min(self.Least, width.Of(shortest))
	}
}
