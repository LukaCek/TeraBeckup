# Backup evidence and release gates

The Storage dashboard separates inclusion in a backup plan from evidence
about a particular snapshot. A historical backup job is not proof of
current repository contents. In order of evidence:

- **No recorded snapshot:** no successful backup with a full snapshot ID
  was found for this dataset and selected repository.
- **Recorded only:** the backup job returned that snapshot ID. A later
  snapshot inventory or verified restore has not confirmed it.
- **Seen in catalog:** a later repository inventory contained the ID.
- **Restore verified:** Restic restored the full snapshot to a new target
  and checked restored contents against the snapshot using `--verify`.
  Earlier successful restores without verification do not count.
- **Missing from newer catalog:** a more recent successful inventory did
  not contain the ID, even if a past restore had been verified.

The dashboard itself reads local evidence only. Opening it does not scan
source files or call the repository; refreshing the catalog is explicit.
A verified restore is not a statement that every original file was
included or that the snapshot is still present indefinitely. A backup
with files that Restic cannot read is not recorded as successful.

## Release checklist

1. Compare a staged source inventory against a complete clean restore.
   Report missing, extra, unreadable and changed files; do not mark a
   partial or interrupted comparison complete. Start with synthetic data.
2. Exercise an intentionally interrupted backup, explicit recovery,
   a new backup attempt, and restore on a fresh isolated installation.
   Preserve existing protections against blindly unlocking a repository.
3. Test the exact candidate image on healthy, disposable TrueNAS storage
   or an isolated ZFS fixture, with no production datasets, accounts or
   app paths. Keep releases and deploys separate from development.

## Compare a staged source with a clean restore

Run this manually outside TrueNAS, on stable staging trees:

    terabeckup -compare-source /staging/source -compare-restored /staging/restored/source compare-restored-copy

Select the actual source subtree within the restore's output when Restic
preserves the original folder hierarchy. The report counts missing, extra,
changed and unreadable entries, with up to 100 relative-path examples. A
non-match exits non-zero. It verifies file content, file types and symlink
targets, not permissions, ownership, ACLs or ZFS metadata. It refuses to
compare overlapping roots, does not repair or remove anything, and does not
mark the NAS dashboard coverage complete automatically.
