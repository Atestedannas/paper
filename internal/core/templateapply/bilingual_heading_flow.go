package templateapply

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
)

var chapterBoundaryNumber = regexp.MustCompile(`^\s*([0-9]+)(?:[ \t、．.]+|\p{Han})`)

func chapterGroupContinues(assignments []roleclassify.Assignment, index int) bool {
	if index+1 >= len(assignments) {
		return false
	}
	current, next := assignments[index], assignments[index+1]
	return current.ChapterGroup != nil && next.ChapterGroup != nil && current.ChapterGroup.ID == next.ChapterGroup.ID && current.ChapterGroup.PrimaryNodeID == current.NodeID && current.Index+1 == next.Index && current.Trusted && next.Trusted
}

func chapterGroupFirst(assignment roleclassify.Assignment) bool {
	return assignment.ChapterGroup == nil || assignment.ChapterGroup.PrimaryNodeID == assignment.NodeID
}

func chapterGroupLast(assignment roleclassify.Assignment) bool {
	if assignment.ChapterGroup == nil {
		return true
	}
	members := assignment.ChapterGroup.MemberNodeIDs
	return len(members) > 0 && members[len(members)-1] == assignment.NodeID
}

// Adjacent translated titles may describe one chapter. A role and a font do
// not prove that the second title starts another chapter.
func unresolvedBilingualHeadingBoundary(assignments []roleclassify.Assignment, index int) bool {
	if index == 0 {
		return false
	}
	previous, current := assignments[index-1], assignments[index]
	if previous.Role != "heading_1" || current.Role != "heading_1" || !previous.Trusted || !current.Trusted || previous.ReviewReason != "" || previous.Index+1 != current.Index {
		return false
	}
	a, b := chapterBoundaryNumber.FindStringSubmatch(previous.Text), chapterBoundaryNumber.FindStringSubmatch(current.Text)
	if len(a) > 1 && len(b) > 1 && a[1] != b[1] {
		return false
	}
	script := func(text string) int {
		latin := false
		for _, ch := range strings.TrimSpace(text) {
			if unicode.Is(unicode.Han, ch) {
				return 1
			}
			latin = latin || unicode.Is(unicode.Latin, ch)
		}
		if latin {
			return 2
		}
		return 0
	}
	left, right := script(previous.Text), script(current.Text)
	return left != 0 && right != 0 && left != right
}
