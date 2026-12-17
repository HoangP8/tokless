package headroom

import "time"

// Watchdog restart policy: a run that stays up at least
// watchdogHealthyRun resets the consecutive-failure counter. Short runs
// (crash or clean exit alike) back off exponentially and eventually give
// up, so a clean-exit crash loop cannot spin at 1s forever.
const (
	watchdogHealthyRun   = 60 * time.Second
	watchdogMaxShortRuns = 5
	watchdogBaseDelay    = time.Second
	watchdogMaxDelay     = 30 * time.Second
)

// watchdogNextDelay records one finished supervised run. consecutive is
// the count of short runs before this one. It returns the updated count,
// the delay before restarting, and whether to give up instead.
func watchdogNextDelay(consecutive int, ranFor time.Duration) (int, time.Duration, bool) {
	if ranFor >= watchdogHealthyRun {
		return 0, watchdogBaseDelay, false
	}
	consecutive++
	if consecutive >= watchdogMaxShortRuns {
		return consecutive, 0, true
	}
	delay := watchdogBaseDelay << (consecutive - 1)
	if delay > watchdogMaxDelay {
		delay = watchdogMaxDelay
	}
	return consecutive, delay, false
}
