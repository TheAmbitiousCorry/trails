package mapwrite

// SyncReport is what trails sync found and did.
type SyncReport struct {
	Finished string // the operation an interrupted journal held; "" when there was none
	Undone   string // why that operation was undone instead of finished, when a file in it had been edited since
	Swept    int    // temporary files removed
	// Reindexed are the index files regenerated or removed because the documents had moved past them
	Reindexed []string
}

// Sync finishes or undoes a change a crash interrupted and removes the temporary files it left; when it found either, it also makes .trail/.gitignore hold them out of git. It regenerates an index the documents moved past (after a hand edit or a merge). A checkout with nothing to finish and a current index is left as it is. The server does the same before every change; the command is for a checkout no server is writing.
func Sync(env Env) (SyncReport, error) {
	h, err := lock(env.Top)
	if err != nil {
		return SyncReport{}, err
	}
	defer h.release()
	if h.report.Finished != "" || h.report.Swept > 0 {
		if err := h.ensureIgnore(); err != nil {
			return h.report, err
		}
	}
	files, err := h.reindex()
	h.report.Reindexed = files
	return h.report, err
}
