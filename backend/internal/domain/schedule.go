package domain

import "time"

// Scrape job kinds.
const (
	JobIndex     = "index"      // refresh the catalogue from the stores' sitemaps
	JobPrices    = "prices"     // the daily run: today's prices for every tracked product
	JobNewPrices = "new_prices" // the quick run: products tracked since the last run
)

// BlockedPause is how long a store that refused us with bot checks is left alone: about a day,
// so it gets one attempt per daily run instead of one every few minutes.
const BlockedPause = 20 * time.Hour

// IndexEvery is how often the catalogue is re-read from the sitemaps.
const IndexEvery = 7 * 24 * time.Hour

// DueJobs says which jobs should run now, given when each last ran (nil if never; lastPrices is
// the last daily run, never a quick one):
// the catalogue index when it is a week old, and prices once per local calendar day after hour.
// Comparing local days means a laptop that slept through the morning catches up when it wakes.
func DueJobs(now time.Time, lastIndex, lastPrices *time.Time, hour int, loc *time.Location) []string {
	due := []string{}
	if lastIndex == nil || now.Sub(*lastIndex) >= IndexEvery {
		due = append(due, JobIndex)
	}
	local := now.In(loc)
	if local.Hour() >= hour && (lastPrices == nil || localDate(*lastPrices, loc).Before(localDate(local, loc))) {
		due = append(due, JobPrices)
	}
	return due
}

func localDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
