package domain

import (
	"math"
	"testing"
)

// All expected numbers in this file were worked out by hand; the steps are in
// the comments.

func same(t *testing.T, name string, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %v, want %v", name, got, want)
	}
	for i := range got {
		if math.Abs(got[i]-want[i]) > 1e-6 {
			t.Errorf("%s: %v, want %v", name, got, want)
			return
		}
	}
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	same(t, name, []float64{got}, []float64{want})
}

func TestMonth(t *testing.T) {
	m, ok := ParseMonth("2026-11-30")
	if !ok || m != "2026-11" || m.Add(3) != "2027-02" || m.Add(-11) != "2025-12" || Month("2027-02").Since(m) != 3 || m.Text() != "Nov 2026" {
		t.Errorf("%s %s %s", m, m.Add(3), m.Add(-11))
	}
	for _, bad := range []string{"", "2026-13", "03/2026", "1890-01"} {
		if _, ok := ParseMonth(bad); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestSimpleMethods(t *testing.T) {
	y := []float64{10, 20, 30, 50}
	got, _ := Model{Method: Naive}.run(y, 2, 4)
	same(t, "last month", got, []float64{50, 50})
	// (20 + 30 + 50) / 3 = 33.333333
	got, _ = Model{Method: Average, N: 3}.run(y, 2, 4)
	same(t, "moving average", got, []float64{33.333333, 33.333333})
	got, _ = Model{Method: LastYear}.run(append([]float64{1, 2}, y...), 6, 4)
	same(t, "same month last year", got, []float64{10, 20, 30, 50, 10, 20})
	// Level 10; error 10, level 0.5x20 + 0.5x10 = 15; error 15, level 22.5;
	// error 27.5, level 36.25. Squares: 100 + 225 + 756.25 = 1081.25.
	got, sse := Model{Method: Smoothing, Alpha: 0.5}.run(y, 1, 4)
	same(t, "smoothing", append(got, sse), []float64{36.25, 1081.25})
}

func TestTrend(t *testing.T) {
	// A straight line goes on as a straight line.
	got, sse := Model{Method: Trend, Alpha: 0.3, Beta: 0.1, Phi: 1}.run([]float64{10, 12, 14, 16}, 3, 4)
	same(t, "line", append(got, sse), []float64{18, 20, 22, 0})
	// α 0.5, β 0.2, φ 0.9, sales 100, 110, 130. Start: level 100, trend 10.
	// Month 2: expected 100 + 9 = 109, error 1, level 0.5x110 + 0.5x109 = 109.5,
	//   trend 0.2 x 9.5 + 0.8 x 9 = 9.1.
	// Month 3: expected 109.5 + 8.19 = 117.69, error 12.31, level 123.845,
	//   trend 0.2 x 14.345 + 0.8 x 8.19 = 9.421.
	// Forecast: 123.845 + 0.9 x 9.421 = 132.3239
	//   and 123.845 + (0.9 + 0.81) x 9.421 = 139.95491.
	got, sse = Model{Method: Trend, Alpha: 0.5, Beta: 0.2, Phi: 0.9}.run([]float64{100, 110, 130}, 2, 4)
	same(t, "damped", append(got, sse), []float64{132.3239, 139.95491, 1 + 151.5361})
	// Falling sales end at 0, not below.
	got, _ = Model{Method: Trend, Alpha: 0.5, Beta: 0.2, Phi: 1}.run([]float64{30, 20, 10}, 2, 4)
	same(t, "falling", got, []float64{0, 0})
}

func TestSeasonsAdditive(t *testing.T) {
	// Pattern of 2 months: 10, 20 | 14, 24 | 20. Average of the first pattern
	// 15, of the second 19, so level 15, trend (19 - 15) / 2 = 2, season -5, +5.
	// α 0.5, β 0.5, γ 0.5.
	// 14: expected 17, forecast 12, error 2; level 0.5x19 + 0.5x17 = 18;
	//   trend 0.5x3 + 0.5x2 = 2.5; season 0.5x(14-18) + 0.5x(-5) = -4.5.
	// 24: expected 20.5, forecast 25.5, error -1.5; level 0.5x19 + 0.5x20.5 = 19.75;
	//   trend 0.5x1.75 + 0.5x2.5 = 2.125; season 0.5x4.25 + 0.5x5 = 4.625.
	// 20: expected 21.875, forecast 17.375, error 2.625; level 0.5x24.5 +
	//   0.5x21.875 = 23.1875; trend 0.5x3.4375 + 0.5x2.125 = 2.78125;
	//   season 0.5x(-3.1875) + 0.5x(-4.5) = -3.84375.
	// Forecast: 23.1875 + 2.78125 + 4.625 = 30.59375,
	//   23.1875 + 5.5625 - 3.84375 = 24.90625.
	got, sse := Model{Method: SeasonAdd, Alpha: 0.5, Beta: 0.5, Gamma: 0.5}.run([]float64{10, 20, 14, 24, 20}, 2, 2)
	same(t, "additive", append(got, sse), []float64{30.59375, 24.90625, 4 + 2.25 + 6.890625})
}

func TestSeasonsMultiplicative(t *testing.T) {
	// 10, 30 | 20, 60. Averages 20 and 40: level 20, trend 10, season 0.5, 1.5.
	// α 0.5, β 0.5, γ 0.5.
	// 20: expected 30, forecast 15, error 5; level 0.5x40 + 0.5x30 = 35;
	//   trend 0.5x15 + 0.5x10 = 12.5; season 0.5x20/35 + 0.5x0.5 = 0.535714286.
	// 60: expected 47.5, forecast 71.25, error -11.25; level 0.5x40 + 0.5x47.5 =
	//   43.75; trend 0.5x8.75 + 0.5x12.5 = 10.625; season 0.5x60/43.75 +
	//   0.5x1.5 = 1.435714286.
	// Forecast: 54.375 x 0.535714286 = 29.129464286, 65 x 1.435714286 = 93.321428571.
	got, sse := Model{Method: SeasonMul, Alpha: 0.5, Beta: 0.5, Gamma: 0.5}.run([]float64{10, 30, 20, 60}, 2, 2)
	same(t, "multiplicative", append(got, sse), []float64{29.129464286, 93.321428571, 25 + 126.5625})
}

func TestCroston(t *testing.T) {
	// Sales 0, 6, 0, 0, 9 with α 0.2. First demand in month 2: size 6, distance
	// 2, rate 0.9 x 6 / 2 = 2.7. Demand after 3 months: size 0.2x9 + 0.8x6 =
	// 6.6, distance 0.2x3 + 0.8x2 = 2.2, rate 0.9 x 6.6 / 2.2 = 2.7.
	got, sse := Model{Method: Intermittent, Alpha: 0.2}.run([]float64{0, 6, 0, 0, 9}, 2, 12)
	same(t, "sporadic", append(got, sse), []float64{2.7, 2.7, 2*2.7*2.7 + 6.3*6.3})
	got, _ = Model{Method: Intermittent, Alpha: 0.2}.run([]float64{0, 0, 0}, 1, 12)
	same(t, "no demand", got, []float64{0})
}

func TestErrors(t *testing.T) {
	// Forecast 110, 90, 60 for sales 100, 100, 50: errors +10, -10, +10.
	// WAPE 30 / 250 = 12 %, bias 10 / 250 = 4 %.
	var e Errors
	e.add(110, 100, 1)
	e.add(90, 100, 1)
	e.add(60, 50, 1)
	near(t, "WAPE", e.WAPE(), 12)
	near(t, "bias", e.Bias(), 4)
	near(t, "forecast", e.Forecast(), 260)
	near(t, "nothing", Errors{}.WAPE(), 0)
}

func TestBacktest(t *testing.T) {
	// Last month as the forecast, two months ahead, last 3 of 10, 20, 30, 40, 50:
	// 30 from 10, 40 from 20, 50 from 30: errors -20 each. WAPE 60 / 120 = 50 %.
	s := test(Naive, []float64{10, 20, 30, 40, 50}, 2, 3, 3)
	if s.Months != 3 {
		t.Fatalf("%+v", s)
	}
	same(t, "test", []float64{s.WAPE, s.Bias, s.MAE, s.RMSE}, []float64{50, -50, 20, 20})
	if s := test(LastYear, []float64{10, 20, 30, 40, 50}, 1, 2, 3); s.Months != 0 || s.Why == "" {
		t.Errorf("tested with a short history: %+v", s)
	}
}

func TestChoice(t *testing.T) {
	r := Rules{Lag: 1, Tests: 6, Window: 3}
	line := make([]float64, 20)
	for i := range line {
		line[i] = 100 + 5*float64(i)
	}
	got := Forecast(line, "", r, 3)
	if got.Model.Method != Trend {
		t.Errorf("line: %s", got.Model.Text())
	}
	same(t, "line", append(got.Values, got.Best.WAPE), []float64{200, 205, 210, 0})

	// A pure yearly pattern: the simplest method that repeats it wins.
	year := []float64{50, 40, 60, 80, 120, 200, 260, 240, 150, 90, 60, 45}
	var y []float64
	for range 4 {
		y = append(y, year...)
	}
	got = Forecast(y, "", r, 12)
	if got.Model.Method != LastYear || len(got.Scores) != len(Methods) {
		t.Errorf("season: %s", got.Model.Text())
	}
	same(t, "season", got.Values, year)

	// A method chosen by hand is used, unless the history does not allow it.
	if got = Forecast(line, Average, r, 1); got.Model.Method != Average || got.Values[0] != 190 {
		t.Errorf("by hand: %+v", got)
	}
	if got = Forecast(line, SeasonAdd, r, 1); got.Model.Method != Trend {
		t.Errorf("impossible method: %+v", got.Model)
	}
	// Two months of history: no test is possible.
	if got = Forecast([]float64{8, 12}, "", r, 2); got.Best.Months != 0 || got.Model.Method != Naive || got.Values[1] != 12 {
		t.Errorf("short: %+v", got)
	}
	if got = Forecast([]float64{8, 12, 13}, "", r, 1); got.Model.Method != Average || got.Values[0] != 11 {
		t.Errorf("three months: %+v", got)
	}
	if got = Forecast(nil, "", r, 2); len(got.Values) != 2 {
		t.Errorf("empty: %+v", got)
	}
}

// Most months without sales make 0 the forecast with the smallest absolute
// error, although something is sold every year. Sporadic demand must not end
// with a forecast of nothing.
func TestSporadicDemandIsNotForecastAsZero(t *testing.T) {
	y := []float64{0, 40, 0, 0, 0, 25, 0, 0, 60, 0, 0, 0, 0, 30, 0, 0, 0, 0, 45, 0, 0, 20, 0, 0, 0, 0, 50, 0}
	r := Forecast(y, "", Rules{Lag: 2, Tests: 12, Window: 3}, 6)
	if r.Values[0] <= 0 {
		t.Fatalf("forecast is 0 with %s", r.Model.Text())
	}
}
