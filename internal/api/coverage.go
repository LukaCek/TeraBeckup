package api

import (
	"context"
	"sort"
	"strings"

	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

type coverageRow struct {
	Dataset       string      `json:"dataset"`
	Repository    string      `json:"repository,omitempty"`
	Status        string      `json:"status"`
	LatestState   store.State `json:"latest_state,omitempty"`
	LatestResult  string      `json:"latest_result,omitempty"`
	LastSuccessAt *int64      `json:"last_success_at_ms,omitempty"`
	LastSnapshot  string      `json:"last_snapshot,omitempty"`
	Evidence      string      `json:"evidence"`
	CatalogAt     *int64      `json:"catalog_at_ms,omitempty"`
	VerifiedAt    *int64      `json:"verified_restore_at_ms,omitempty"`
}

func backupCoverage(ctx context.Context, state *store.Store, report truenas.Report, selections map[string]truenas.Selection) ([]coverageRow, error) {
	chosen := make(map[string]string, len(selections))
	for repo, sel := range selections {
		chosen[sel.Dataset] = repo
	}
	pools := make(map[string]truenas.PoolInfo, len(report.Pools))
	for _, p := range report.Pools {
		pools[p.Name] = p
	}
	rows := make([]coverageRow, 0, len(report.Datasets)+len(selections))
	added := make(map[string]bool, len(report.Datasets))
	for _, d := range report.Datasets {
		// Report filesystem datasets and ZVOLs separately from internal mountpoints;
		// an included parent never implies included children.
		if d.Type != "FILESYSTEM" && d.Type != "VOLUME" {
			continue
		}
		row := coverageRow{Dataset: d.ID, Repository: chosen[d.ID], Status: "not_selected", Evidence: "no_snapshot"}
		added[d.ID] = true
		if row.Repository != "" {
			sel := selections[row.Repository]
			p, ok := pools[d.Pool]
			switch {
			case !report.Supported || !ok || !d.Dataset.Eligible() || p.GUID != sel.PoolGUID || d.Mountpoint == nil || *d.Mountpoint != sel.Source:
				row.Status = "selected_unavailable"
			case !p.Health.Allowed:
				row.Status = "selected_blocked"
			default:
				row.Status = "selected"
			}
			// Do not attribute history to a different pool incarnation or mount.
			if row.Status != "selected_unavailable" {
				last, success, err := state.BackupHistory(ctx, row.Repository, sel.Source)
				if err != nil {
					return nil, err
				}
				if last != nil {
					row.LatestState, row.LatestResult = last.State, last.ResultCode
				}
				if success != nil {
					row.LastSuccessAt, row.LastSnapshot = success.FinishedAt, success.OutputSnapshot
					if err := snapshotEvidence(ctx, state, &row, success.ID); err != nil {
						return nil, err
					}
				}
			}
		} else if !strings.Contains(d.ID, "/") || !d.Dataset.Eligible() {
			row.Status = "not_eligible"
		}
		rows = append(rows, row)
	}
	for repo, sel := range selections {
		if !added[sel.Dataset] {
			rows = append(rows, coverageRow{Dataset: sel.Dataset, Repository: repo, Status: "selected_unavailable", Evidence: "no_snapshot"})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Dataset < rows[j].Dataset })
	return rows, nil
}

// Evidence is about this exact recorded snapshot, not completeness of the
// source. Inspection only reads local job/catalog history; no remote reads.
func snapshotEvidence(ctx context.Context, state *store.Store, row *coverageRow, backupID int64) error {
	row.Evidence = "recorded_only"
	restore, err := state.VerifiedRestore(ctx, row.Repository, row.LastSnapshot, backupID)
	if err != nil {
		return err
	}
	lastEvidenceID := backupID
	if restore != nil {
		row.VerifiedAt = restore.FinishedAt
		row.Evidence = "restore_verified"
		lastEvidenceID = restore.ID
	}
	catalog, err := state.SnapshotCatalog(ctx, row.Repository)
	if err != nil {
		return err
	}
	if catalog.JobID <= lastEvidenceID {
		return nil
	}
	row.CatalogAt = &catalog.CapturedAtMS
	for _, entry := range catalog.Entries {
		if entry.ID == row.LastSnapshot {
			if restore == nil {
				row.Evidence = "listed_in_catalog"
			}
			return nil
		}
	}
	row.Evidence = "missing_from_catalog"
	return nil
}
