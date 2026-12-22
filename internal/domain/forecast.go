package domain

import (
	"fmt"
	"math"
)

// Season is the length of the yearly pattern in months.
const Season = 12

// Forecasting methods, from simple to complex. When two methods test equally
// well, the simpler one is taken.
const (
	Naive         = "naive"
	Average       = "average"
	Smoothing     = "ses"
	Trend         = "holt"
	LastYear      = "seasonal_naive"
	SeasonAdd     = "hw_add"
	SeasonMul     = "hw_mul"
	Intermittent  = "croston"
	bestOfAll     = "" // let the test decide
	minForSeasons = 2 * Season
)

// Methods lists the methods in the order in which they are tried.
var Methods = []string{Naive, Average, Smoothing, Trend, LastYear, SeasonAdd, SeasonMul, Intermittent}

// MethodName is a method in words.
func MethodName(m string) string {
	switch m {
	case Naive:
		return "Last month"
	case Average:
		return "Moving average"
	case Smoothing:
		return "Exponential smoothing"
	case Trend:
		return "Trend (Holt)"
	case LastYear:
		return "Same month last year"
	case SeasonAdd:
		return "Trend and season, additive (Holt-Winters)"
	case SeasonMul:
		return "Trend and season, multiplicative (Holt-Winters)"
	case Intermittent:
		return "Sporadic demand (Croston, SBA)"
	}
	return "Best in the test"
}

// Model is a method with its parameters.
type Model struct {
	Method string  `json:"method"`
	N      int     `json:"n,omitempty"`     // months of the moving average
	Alpha  float64 `json:"alpha,omitempty"` // weight of the newest value in the level
	Beta   float64 `json:"beta,omitempty"`  // in the trend
	Gamma  float64 `json:"gamma,omitempty"` // in the season
	Phi    float64 `json:"phi,omitempty"`   // damping of the trend
}

// Text is the method with its parameters.
func (m Model) Text() string {
	switch m.Method {
	case Average:
		return fmt.Sprintf("Moving average of %d months", m.N)
	case Smoothing:
		return fmt.Sprintf("Exponential smoothing, α %g", m.Alpha)
	case Trend:
		return fmt.Sprintf("Trend (Holt), α %g, β %g, φ %g", m.Alpha, m.Beta, m.Phi)
	case SeasonAdd, SeasonMul:
		return fmt.Sprintf("%s, α %g, β %g, γ %g", MethodName(m.Method), m.Alpha, m.Beta, m.Gamma)
	case Intermittent:
		return fmt.Sprintf("Sporadic demand (Croston, SBA), α %g", m.Alpha)
	}
	return MethodName(m.Method)
}

// needs is the shortest history a method can work with.
func needs(method string, n int) int {
	switch method {
	case Naive:
		return 1
	case Average:
		return n
	case Smoothing:
		return 3
	case Trend:
		return 4
	case LastYear:
		return Season
	case SeasonAdd, SeasonMul:
		return minForSeasons
	}
	return 6
}

// run feeds the history y into the model. It returns the forecast for the next
// h months and the sum of squared errors of the one-month forecasts on the way,
// which the parameter search uses. season is the length of the pattern.
func (m Model) run(y []float64, h, season int) (out []float64, sse float64) {
	out = make([]float64, h)
	n := len(y)
	if n == 0 {
		return out, 0
	}
	switch m.Method {
	case Naive:
		for i := range out {
			out[i] = y[n-1]
		}
	case Average:
		k := max(1, min(m.N, n))
		sum := 0.0
		for _, v := range y[n-k:] {
			sum += v
		}
		for i := range out {
			out[i] = sum / float64(k)
		}
	case LastYear:
		for i := range out {
			if n >= season {
				out[i] = y[n-season+i%season]
			}
		}
	case Smoothing:
		// level = α × sales + (1 − α) × level, starting with the first month.
		level := y[0]
		for _, v := range y[1:] {
			sse += (v - level) * (v - level)
			level = m.Alpha*v + (1-m.Alpha)*level
		}
		for i := range out {
			out[i] = level
		}
	case Trend:
		sse = m.trend(y, out)
	case SeasonAdd, SeasonMul:
		sse = m.seasons(y, out, season)
	case Intermittent:
		sse = m.croston(y, out)
	}
	for i := range out {
		out[i] = max(0, out[i]) // nobody sells less than nothing
	}
	return out, sse
}

// trend is Holt's method with a damped trend:
//
//	level' = α × sales + (1 − α) × (level + φ × trend)
//	trend' = β × (level' − level) + (1 − β) × φ × trend
//	forecast for month h = level + (φ + φ² + … + φ^h) × trend
//
// It starts with level = first month, trend = second − first month.
func (m Model) trend(y, out []float64) (sse float64) {
	if len(y) < 2 {
		for i := range out {
			out[i] = y[0]
		}
		return 0
	}
	level, slope := y[0], y[1]-y[0]
	for _, v := range y[1:] {
		expected := level + m.Phi*slope
		sse += (v - expected) * (v - expected)
		next := m.Alpha*v + (1-m.Alpha)*expected
		slope = m.Beta*(next-level) + (1-m.Beta)*m.Phi*slope
		level = next
	}
	damp, sum := 1.0, 0.0
	for i := range out {
		damp *= m.Phi
		sum += damp
		out[i] = level + sum*slope
	}
	return sse
}

// seasons is the Holt-Winters method. Additive:
//
//	level' = α × (sales − season) + (1 − α) × (level + trend)
//	trend' = β × (level' − level) + (1 − β) × trend
//	season' = γ × (sales − level') + (1 − γ) × season
//	forecast for month h = level + h × trend + season of that month
//
// Multiplicative: division and multiplication take the place of − and + for
// the season. It starts with level = average of the first year, trend =
// (average of the second − average of the first year) ÷ length of the season,
// season = first year compared with its average.
func (m Model) seasons(y, out []float64, season int) (sse float64) {
	if len(y) < 2*season {
		return 0
	}
	first, second := mean(y[:season]), mean(y[season:2*season])
	level, slope := first, (second-first)/float64(season)
	mul := m.Method == SeasonMul
	pattern := make([]float64, season)
	for i := range pattern {
		if !mul {
			pattern[i] = y[i] - level
		} else if level > 0 {
			pattern[i] = y[i] / level
		}
	}
	for t := season; t < len(y); t++ {
		i, v := t%season, y[t]
		expected := level + slope
		var forecast, clean float64
		if mul {
			forecast, clean = expected*pattern[i], expected
			if pattern[i] > 0 {
				clean = v / pattern[i]
			}
		} else {
			forecast, clean = expected+pattern[i], v-pattern[i]
		}
		sse += (v - forecast) * (v - forecast)
		next := m.Alpha*clean + (1-m.Alpha)*expected
		slope = m.Beta*(next-level) + (1-m.Beta)*slope
		level = next
		if !mul {
			pattern[i] = m.Gamma*(v-level) + (1-m.Gamma)*pattern[i]
		} else if level > 0 {
			pattern[i] = m.Gamma*v/level + (1-m.Gamma)*pattern[i]
		}
	}
	for i := range out {
		p := pattern[(len(y)+i)%season]
		if mul {
			out[i] = (level + float64(i+1)*slope) * p
		} else {
			out[i] = level + float64(i+1)*slope + p
		}
	}
	return sse
}

// croston forecasts demand that comes only now and then. Size and distance of
// the orders are smoothed one by one, each time there is a demand:
//
//	size' = α × sales + (1 − α) × size
//	distance' = α × months since the last demand + (1 − α) × distance
//	forecast = (1 − α ÷ 2) × size ÷ distance   (Syntetos-Boylan correction)
//
// It starts with the first demand and the number of its month.
func (m Model) croston(y, out []float64) (sse float64) {
	size, distance, since, rate := 0.0, 0.0, 0, 0.0
	for t, v := range y {
		since++
		if size > 0 {
			sse += (v - rate) * (v - rate)
		}
		if v <= 0 {
			continue
		}
		if size == 0 {
			size, distance = v, float64(t+1)
		} else {
			size = m.Alpha*v + (1-m.Alpha)*size
			distance = m.Alpha*float64(since) + (1-m.Alpha)*distance
		}
		since = 0
		rate = (1 - m.Alpha/2) * size / distance
	}
	for i := range out {
		out[i] = rate
	}
	return sse
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

var (
	alphas = []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9}
	betas  = []float64{0.05, 0.1, 0.2, 0.3}
	gammas = []float64{0.05, 0.1, 0.2, 0.3, 0.5}
)

// candidates are the parameters that the search tries.
func candidates(method string, n int) []Model {
	var out []Model
	switch method {
	case Average:
		return []Model{{Method: Average, N: n}}
	case Smoothing:
		for _, a := range alphas {
			out = append(out, Model{Method: method, Alpha: a})
		}
	case Trend:
		for _, a := range alphas {
			for _, b := range betas {
				for _, p := range []float64{0.8, 0.9, 1} {
					out = append(out, Model{Method: method, Alpha: a, Beta: b, Phi: p})
				}
			}
		}
	case SeasonAdd, SeasonMul:
		for _, a := range alphas {
			for _, b := range betas {
				for _, g := range gammas {
					out = append(out, Model{Method: method, Alpha: a, Beta: b, Gamma: g})
				}
			}
		}
	case Intermittent:
		for _, a := range []float64{0.05, 0.1, 0.15, 0.2, 0.3} {
			out = append(out, Model{Method: method, Alpha: a})
		}
	default:
		return []Model{{Method: method}}
	}
	return out
}

// sporadic reports whether a quarter of the months or more have no sales.
func sporadic(y []float64) bool {
	zero := 0
	for _, v := range y {
		if v == 0 {
			zero++
		}
	}
	return zero*4 >= len(y)
}

// usable says whether a method can work with this history, and if not, why.
func usable(method string, y []float64, n int) string {
	if k := needs(method, n); len(y) < k {
		return fmt.Sprintf("needs %d months, there are %d", k, len(y))
	}
	zero, demands := 0, 0
	for _, v := range y {
		if v == 0 {
			zero++
		} else {
			demands++
		}
	}
	switch {
	case method == SeasonMul && zero > 0:
		return "needs sales in every month"
	case method == Intermittent && demands < 2:
		return "needs at least two months with sales"
	case method == Intermittent && !sporadic(y):
		return "only for products without sales in a quarter of the months or more"
	}
	return ""
}

// fit finds the parameters with the smallest squared error over the history.
func fit(method string, y []float64, n int) Model {
	list := candidates(method, n)
	best, least := list[0], math.Inf(1)
	if len(list) == 1 {
		return best
	}
	for _, m := range list {
		if _, sse := m.run(y, 1, Season); sse < least-1e-9 {
			best, least = m, sse
		}
	}
	return best
}

// Score is the result of one method in the test.
type Score struct {
	Method string  `json:"method"`
	Why    string  `json:"why,omitempty"` // why it was not tested
	Months int     `json:"months"`
	WAPE   float64 `json:"wape"` // sum of absolute errors / sum of sales x 100
	Bias   float64 `json:"bias"` // sum of errors / sum of sales x 100
	MAE    float64 `json:"mae"`
	RMSE   float64 `json:"rmse"`
}

// Name is the method in words.
func (s Score) Name() string { return MethodName(s.Method) }

// Empty reports a test over months without any sales: there is an error, but no
// percentage.
func (s Score) Empty() bool { return s.WAPE == 0 && s.MAE > 0 }

// Errors collects forecast errors. An error is forecast minus sales.
type Errors struct {
	N                     int
	abs, sum, square, net float64
}

// add takes one month in. weight turns pieces into value when products are
// added up.
func (e *Errors) add(forecast, sales, weight float64) {
	d := (forecast - sales) * weight
	e.N++
	e.abs += math.Abs(d)
	e.net += d
	e.square += d * d
	e.sum += sales * weight
}

// Sales is the sum of the sales.
func (e Errors) Sales() float64 { return e.sum }

// Forecast is the sum of the forecasts.
func (e Errors) Forecast() float64 { return e.sum + e.net }

// WAPE is the weighted absolute percentage error.
func (e Errors) WAPE() float64 { return share(e.abs, e.sum) * 100 }

// Bias is above 0 when the forecast was too high.
func (e Errors) Bias() float64 { return share(e.net, e.sum) * 100 }

func share(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// test forecasts the last months of the history again, each time with only the
// months that were known lag months before. This shows how good a method would
// have been.
func test(method string, y []float64, lag, months, n int) Score {
	s := Score{Method: method}
	from := len(y) - months // first month that is forecast
	if from-lag+1 < 1 {
		s.Why = "history too short for a test"
		return s
	}
	if s.Why = usable(method, y[:from-lag+1], n); s.Why != "" {
		s.Why += " before the test starts"
		return s
	}
	var e Errors
	for t := from; t < len(y); t++ {
		known := y[:t-lag+1]
		f, _ := fit(method, known, n).run(known, lag, Season)
		e.add(f[lag-1], y[t], 1)
	}
	s.Months, s.WAPE, s.Bias = e.N, e.WAPE(), e.Bias()
	s.MAE, s.RMSE = e.abs/float64(e.N), math.Sqrt(e.square/float64(e.N))
	return s
}

// Rules are the settings of the calculation.
type Rules struct {
	Lag    int `json:"lag"`    // months between planning and the month that counts
	Tests  int `json:"tests"`  // months in the test
	Window int `json:"window"` // months of the moving average
}

// Result is a calculated forecast.
type Result struct {
	Model  Model
	Scores []Score
	Best   Score // score of the chosen method; Months 0 = not tested
	Values []float64
}

// Forecast calculates the next h months. With an empty method, all usable
// methods are tested and the one with the smallest average absolute error is
// taken. Short histories have fewer test months, and without any test the
// moving average or the last month is used.
func Forecast(y []float64, method string, r Rules, h int) Result {
	var out Result
	months := min(r.Tests, len(y)-r.Lag-2)
	if months > 0 {
		for _, m := range Methods {
			out.Scores = append(out.Scores, test(m, y, r.Lag, months, r.Window))
		}
	}
	if method != bestOfAll && usable(method, y, r.Window) != "" {
		method = bestOfAll
	}
	if method == bestOfAll {
		method = Naive
		if len(y) >= r.Window {
			method = Average
		}
		least := math.Inf(1)
		for _, s := range out.Scores {
			e := s.MAE
			if sporadic(y) {
				e = s.RMSE
			}
			if s.Months > 0 && e < least-1e-9 {
				method, least = s.Method, e
			}
		}
	}
	for _, s := range out.Scores {
		if s.Method == method {
			out.Best = s
		}
	}
	out.Model = fit(method, y, r.Window)
	out.Values, _ = out.Model.run(y, h, Season)
	for i, v := range out.Values {
		out.Values[i] = math.Round(v*100) / 100
	}
	return out
}
