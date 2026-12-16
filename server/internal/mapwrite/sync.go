package mapwrite

// SyncReport is what trails sync found and did.
type SyncReport struct {
	Finished string // the operation an interrupted journal held, finished now; "" when there was none
	Swept    int    // temporary files removed
}

// Sync finishes a change a crash interrupted, removes the temporary files it left and keeps .trail/.gitignore holding them out of git. The server does the same before every change; the command is for a checkout no server is writing.
func Sync(env Env) (SyncReport, error) {
	h, err := lock(env.Top)
	if err != nil {
		return SyncReport{}, err
	}
	defer h.release()
	return h.report, nil
}
