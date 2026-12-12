package web

import (
	"context"
	"math"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/store"
)

// ftpTimeline builds the FTP history from the profile, the tests and the best
// 20 minutes of every activity.
func (s *Server) ftpTimeline(ctx context.Context) (*analysis.FTPTimeline, []store.FTPTestResult, error) {
	manual, err := s.store.ProfileHistory(ctx, "ftp")
	if err != nil {
		return nil, nil, err
	}
	tests, err := s.store.FTPTests(ctx)
	if err != nil {
		return nil, nil, err
	}
	bests, err := s.store.Best20s(ctx)
	if err != nil {
		return nil, nil, err
	}
	return analysis.NewFTPTimeline(manual, tests, bests), tests, nil
}

// activityLoad is the training load of one activity.
type activityLoad struct {
	Value  float64
	Source string  // analysis.LoadPower, LoadHR, LoadEstimate
	FTP    float64 // the FTP it was computed with
}

// training is the load of every activity and fitness and fatigue per day.
type training struct {
	Loads map[int64]activityLoad
	Days  []analysis.Day // up to today
}

// today returns the day of the training state for today.
func (t *training) today() (analysis.Day, bool) {
	if len(t.Days) == 0 {
		return analysis.Day{}, false
	}
	return t.Days[len(t.Days)-1], true
}

func (s *Server) training(ctx context.Context, p profile) (*training, error) {
	ins, err := s.store.LoadInputs(ctx)
	if err != nil {
		return nil, err
	}
	t := &training{Loads: map[int64]activityLoad{}}
	daily := map[time.Time]float64{}
	for _, in := range ins {
		ftp := 0.0
		if p.ftp != nil {
			ftp, _ = p.ftp.At(in.Start.Add(-time.Second)) // a test sets the FTP for what follows
		}
		maxHR, _ := p.MaxHRAt(in.Start)
		v, src := analysis.Load(in, ftp, maxHR)
		if src == "" {
			continue
		}
		t.Loads[in.ID] = activityLoad{Value: v, Source: src, FTP: ftp}
		daily[analysis.DayOf(in.Local)] += v
	}
	now := time.Now().In(s.cfg.Zone)
	t.Days = analysis.Fitness(daily, analysis.DayOf(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)))
	return t, nil
}

// formState names the form: how rested against how fit.
func formState(form float64) string {
	switch {
	case form > 25:
		return "Very fresh"
	case form > 5:
		return "Fresh"
	case form > -10:
		return "Balanced"
	case form > -30:
		return "Training"
	}
	return "Overreaching"
}

// round1 rounds for display.
func round1(v float64) float64 { return math.Round(v*10) / 10 }
