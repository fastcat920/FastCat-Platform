package cutover

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// SourceLines is captured independently from the old account's effective
// authorization (including overrides), not copied from the proposed plan.
// The report uses 1-based positions, never email, credentials or server names.
type AccessIssue struct {
	Row     int    `json:"account_row"`
	Wave    int    `json:"wave"`
	Reason  string `json:"reason"`
	Added   int    `json:"would_add"`
	Removed int    `json:"would_remove"`
}
type AccessReport struct {
	Accounts int           `json:"accounts"`
	Matched  int           `json:"matched"`
	Issues   []AccessIssue `json:"issues"`
}

func (x Export) ReviewAccess() (AccessReport, error) {
	out := AccessReport{Accounts: len(x.Accounts), Issues: []AccessIssue{}}
	if x.Format != Format || len(x.Accounts) == 0 || len(x.Accounts) > 50000 {
		return out, ErrManifest
	}
	grants := map[string]map[string]bool{}
	sources := map[string]string{}
	targets := map[string]string{}
	for _, plan := range x.Plans {
		pid := plan.Item.Plan
		if !code.MatchString(pid) || grants[pid] != nil || len(plan.Lines) == 0 {
			return out, ErrManifest
		}
		grants[pid] = map[string]bool{}
		for _, l := range plan.Lines {
			if !code.MatchString(l.Old) || !code.MatchString(l.Target) || grants[pid][l.Old] ||
				(sources[l.Old] != "" && sources[l.Old] != l.Target) || (targets[l.Target] != "" && targets[l.Target] != l.Old) {
				return out, ErrManifest
			}
			sources[l.Old] = l.Target
			targets[l.Target] = l.Old
			grants[pid][l.Old] = true
		}
	}
	for i, a := range x.Accounts {
		want, ok := grants[a.Plan]
		if !ok {
			return out, ErrManifest
		}
		issue := AccessIssue{Row: i + 1, Wave: a.Wave}
		if a.SourceLines == nil {
			issue.Reason = "missing_source"
		} else {
			original := map[string]bool{}
			for _, id := range *a.SourceLines {
				if !code.MatchString(id) || original[id] {
					return out, ErrManifest
				}
				original[id] = true
				if !want[id] {
					issue.Removed++
				}
			}
			issue.Added = len(want) - (len(original) - issue.Removed)
			switch {
			case issue.Added > 0 && issue.Removed > 0:
				issue.Reason = "changed"
			case issue.Added > 0:
				issue.Reason = "expanded"
			case issue.Removed > 0:
				issue.Reason = "reduced"
			default:
				out.Matched++
				continue
			}
		}
		out.Issues = append(out.Issues, issue)
	}
	return out, nil
}

// Line IDs cannot contain commas. Store the approved target set in the
// offline handover map, independent of subsequent operator edits.
func approvedSet(p Plan) string {
	targets := make([]string, 0, len(p.Lines))
	for _, l := range p.Lines {
		targets = append(targets, l.Target)
	}
	sort.Strings(targets)
	return strings.Join(targets, ",")
}

func checkAccess(ctx context.Context, tx pgx.Tx, batch string) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT count(*)>0 AND bool_and(g.current_id IS NOT NULL AND
 g.current_id IS NOT DISTINCT FROM
 (SELECT string_agg(l.line_id,',' ORDER BY l.line_id COLLATE "C") FROM plan_lines l WHERE l.plan_id=p.current_id))
 FROM handover_map p LEFT JOIN handover_map g ON g.batch=p.batch AND g.original=p.original AND g.kind='approved-lines'
 WHERE p.batch=$1 AND p.kind='plan'`, batch).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: plan access differs from approved mapping", ErrHold)
	}
	return nil
}
