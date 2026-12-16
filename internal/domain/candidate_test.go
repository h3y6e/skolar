package domain_test

import (
	"slices"
	"testing"

	"github.com/h3y6e/skolar/internal/domain"
)

func TestFilterCandidates(t *testing.T) {
	t.Parallel()

	candidates := []domain.UpdateCandidate{
		{SkillName: "a", Status: domain.StatusUpToDate},
		{SkillName: "b", Status: domain.StatusUpdateAvailable},
		{SkillName: "c", Status: domain.StatusCheckFailed},
	}

	for _, tc := range []struct {
		name   string
		filter []string
		want   []string
	}{
		{"filter が nil のとき、全件が返る", nil, []string{"a", "b", "c"}},
		{"filter が空のとき、全件が返る", []string{}, []string{"a", "b", "c"}},
		{"スキルを指定したとき、そのスキルだけに絞られる", []string{"b"}, []string{"b"}},
		{"複数のスキルを指定したとき、それらだけに絞られる", []string{"a", "c"}, []string{"a", "c"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act
			result := domain.FilterCandidates(candidates, tc.filter)

			// Assert
			var got []string
			for _, c := range result {
				got = append(got, c.SkillName)
			}

			if !slices.Equal(got, tc.want) {
				t.Errorf("FilterCandidates() = %v, want %v", got, tc.want)
			}
		})
	}
}
