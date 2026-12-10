package headerarchive

// ActiveRun returns the dataset and status snapshot of the run in flight, or
// running=false when the pilot is idle. It lets callers outside the package
// describe or cancel the active run without knowing its provider and group.
func (p *Pilot) ActiveRun() (provider, group string, status Status, running bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel == nil {
		return "", "", Status{}, false
	}
	return p.provider, p.group, p.snapshot(), true
}

// CancelActive requests cancellation of whichever run is active, regardless of
// its provider and group. It reports the status after the request.
func (p *Pilot) CancelActive() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel == nil {
		return Status{State: "idle"}
	}
	p.cancel()
	return p.snapshot()
}
