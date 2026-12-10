package promql

import "sort"

// FuncDoc describes a function or aggregation for the query editors.
type FuncDoc struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Doc       string `json:"doc"`
	Kind      string `json:"kind"` // function, aggregation
}

// funcDocs are the editors' hover texts, in WeManageIt's own words.
var funcDocs = map[string][2]string{
	"abs":                          {"abs(v instant-vector)", "Absolute value of each sample."},
	"absent":                       {"absent(v instant-vector)", "1 with the selector's labels when the vector is empty; nothing otherwise. Useful to alert on missing series."},
	"absent_over_time":             {"absent_over_time(v range-vector)", "1 when the range holds no samples; nothing otherwise."},
	"acos":                         {"acos(v instant-vector)", "Arccosine of each sample, in radians."},
	"acosh":                        {"acosh(v instant-vector)", "Inverse hyperbolic cosine of each sample."},
	"asin":                         {"asin(v instant-vector)", "Arcsine of each sample, in radians."},
	"asinh":                        {"asinh(v instant-vector)", "Inverse hyperbolic sine of each sample."},
	"atan":                         {"atan(v instant-vector)", "Arctangent of each sample, in radians."},
	"atanh":                        {"atanh(v instant-vector)", "Inverse hyperbolic tangent of each sample."},
	"avg_over_time":                {"avg_over_time(v range-vector)", "Average of each series' samples in the range."},
	"ceil":                         {"ceil(v instant-vector)", "Rounds each sample up to an integer."},
	"changes":                      {"changes(v range-vector)", "How many times each series' value changed in the range."},
	"clamp":                        {"clamp(v instant-vector, min scalar, max scalar)", "Limits each sample to between min and max."},
	"clamp_max":                    {"clamp_max(v instant-vector, max scalar)", "Limits each sample to at most max."},
	"clamp_min":                    {"clamp_min(v instant-vector, min scalar)", "Limits each sample to at least min."},
	"cos":                          {"cos(v instant-vector)", "Cosine of each sample (radians)."},
	"cosh":                         {"cosh(v instant-vector)", "Hyperbolic cosine of each sample."},
	"count_over_time":              {"count_over_time(v range-vector)", "Number of samples of each series in the range."},
	"day_of_month":                 {"day_of_month(v=vector(time()) instant-vector)", "Day of the month (1 to 31) of each timestamp, in UTC."},
	"day_of_week":                  {"day_of_week(v=vector(time()) instant-vector)", "Day of the week (0 for Sunday to 6) of each timestamp, in UTC."},
	"day_of_year":                  {"day_of_year(v=vector(time()) instant-vector)", "Day of the year (1 to 366) of each timestamp, in UTC."},
	"days_in_month":                {"days_in_month(v=vector(time()) instant-vector)", "Number of days in the month of each timestamp, in UTC."},
	"deg":                          {"deg(v instant-vector)", "Converts radians to degrees."},
	"delta":                        {"delta(v range-vector)", "Difference between the first and last value of each gauge in the range, extrapolated to the range's edges."},
	"deriv":                        {"deriv(v range-vector)", "Per-second slope of each gauge in the range, by linear regression."},
	"double_exponential_smoothing": {"double_exponential_smoothing(v range-vector, sf scalar, tf scalar)", "Smoothed value of each gauge; sf weighs recent data, tf the trend, both between 0 and 1."},
	"exp":                          {"exp(v instant-vector)", "e raised to each sample."},
	"first_over_time":              {"first_over_time(v range-vector)", "Oldest sample of each series in the range."},
	"floor":                        {"floor(v instant-vector)", "Rounds each sample down to an integer."},
	"histogram_quantile":           {"histogram_quantile(φ scalar, b instant-vector)", "The φ-quantile (0 to 1) from classic histogram buckets (series with an le label), usually over rate() of _bucket series."},
	"holt_winters":                 {"holt_winters(v range-vector, sf scalar, tf scalar)", "The former name of double_exponential_smoothing."},
	"hour":                         {"hour(v=vector(time()) instant-vector)", "Hour of the day (0 to 23) of each timestamp, in UTC."},
	"idelta":                       {"idelta(v range-vector)", "Difference between the last two samples of each gauge in the range."},
	"increase":                     {"increase(v range-vector)", "How much each counter grew in the range, allowing for resets and extrapolated to the range's edges."},
	"irate":                        {"irate(v range-vector)", "Per-second rate from the last two samples of each counter; reacts fast, for volatile counters."},
	"label_join":                   {"label_join(v instant-vector, dst string, separator string, src string...)", "Sets dst to the values of the src labels joined by separator."},
	"label_replace":                {"label_replace(v instant-vector, dst string, replacement string, src string, regex string)", "Sets dst from src when regex matches the whole value; replacement can use $1, $2."},
	"last_over_time":               {"last_over_time(v range-vector)", "Newest sample of each series in the range."},
	"ln":                           {"ln(v instant-vector)", "Natural logarithm of each sample."},
	"log10":                        {"log10(v instant-vector)", "Base-10 logarithm of each sample."},
	"log2":                         {"log2(v instant-vector)", "Base-2 logarithm of each sample."},
	"mad_over_time":                {"mad_over_time(v range-vector)", "Median absolute deviation of each series' samples in the range."},
	"max_over_time":                {"max_over_time(v range-vector)", "Largest sample of each series in the range."},
	"min_over_time":                {"min_over_time(v range-vector)", "Smallest sample of each series in the range."},
	"minute":                       {"minute(v=vector(time()) instant-vector)", "Minute of the hour (0 to 59) of each timestamp, in UTC."},
	"month":                        {"month(v=vector(time()) instant-vector)", "Month (1 to 12) of each timestamp, in UTC."},
	"pi":                           {"pi()", "The number π."},
	"predict_linear":               {"predict_linear(v range-vector, t scalar)", "Value each gauge will have t seconds from now, by linear regression over the range."},
	"present_over_time":            {"present_over_time(v range-vector)", "1 for every series with a sample in the range."},
	"quantile_over_time":           {"quantile_over_time(φ scalar, v range-vector)", "The φ-quantile (0 to 1) of each series' samples in the range."},
	"rad":                          {"rad(v instant-vector)", "Converts degrees to radians."},
	"rate":                         {"rate(v range-vector)", "Per-second average rate of increase of each counter over the range, allowing for resets. Use a range of at least four collection intervals ($__rate_interval)."},
	"resets":                       {"resets(v range-vector)", "How many times each counter reset in the range."},
	"round":                        {"round(v instant-vector, to_nearest=1 scalar)", "Rounds each sample to the nearest multiple of to_nearest."},
	"scalar":                       {"scalar(v instant-vector)", "The sample of a one-series vector as a scalar; NaN otherwise."},
	"sgn":                          {"sgn(v instant-vector)", "1 for positive samples, -1 for negative, 0 for zero."},
	"sin":                          {"sin(v instant-vector)", "Sine of each sample (radians)."},
	"sinh":                         {"sinh(v instant-vector)", "Hyperbolic sine of each sample."},
	"sort":                         {"sort(v instant-vector)", "Orders an instant result by value, smallest first."},
	"sort_by_label":                {"sort_by_label(v instant-vector, label string...)", "Orders an instant result by the labels' values (numbers in them compare as numbers)."},
	"sort_by_label_desc":           {"sort_by_label_desc(v instant-vector, label string...)", "Like sort_by_label, in reverse order."},
	"sort_desc":                    {"sort_desc(v instant-vector)", "Orders an instant result by value, largest first."},
	"sqrt":                         {"sqrt(v instant-vector)", "Square root of each sample."},
	"stddev_over_time":             {"stddev_over_time(v range-vector)", "Population standard deviation of each series' samples in the range."},
	"stdvar_over_time":             {"stdvar_over_time(v range-vector)", "Population variance of each series' samples in the range."},
	"sum_over_time":                {"sum_over_time(v range-vector)", "Sum of each series' samples in the range."},
	"tan":                          {"tan(v instant-vector)", "Tangent of each sample (radians)."},
	"tanh":                         {"tanh(v instant-vector)", "Hyperbolic tangent of each sample."},
	"time":                         {"time()", "Evaluation time, in seconds since 1970."},
	"timestamp":                    {"timestamp(v instant-vector)", "Time of each sample, in seconds since 1970."},
	"ts_of_last_over_time":         {"ts_of_last_over_time(v range-vector)", "Time of the newest sample of each series in the range, in seconds."},
	"ts_of_max_over_time":          {"ts_of_max_over_time(v range-vector)", "Time of the latest largest sample of each series in the range, in seconds."},
	"ts_of_min_over_time":          {"ts_of_min_over_time(v range-vector)", "Time of the latest smallest sample of each series in the range, in seconds."},
	"vector":                       {"vector(s scalar)", "A one-series vector without labels holding the scalar."},
	"year":                         {"year(v=vector(time()) instant-vector)", "Year of each timestamp, in UTC."},

	"sum":          {"sum [by|without (labels)] (v)", "Sum over the series of each group."},
	"avg":          {"avg [by|without (labels)] (v)", "Average over the series of each group."},
	"min":          {"min [by|without (labels)] (v)", "Smallest value of each group."},
	"max":          {"max [by|without (labels)] (v)", "Largest value of each group."},
	"count":        {"count [by|without (labels)] (v)", "Number of series in each group."},
	"group":        {"group [by|without (labels)] (v)", "1 for each group; shows which label values exist."},
	"stddev":       {"stddev [by|without (labels)] (v)", "Population standard deviation over each group."},
	"stdvar":       {"stdvar [by|without (labels)] (v)", "Population variance over each group."},
	"topk":         {"topk [by|without (labels)] (k, v)", "The k largest series of each group, with their labels."},
	"bottomk":      {"bottomk [by|without (labels)] (k, v)", "The k smallest series of each group, with their labels."},
	"limitk":       {"limitk [by|without (labels)] (k, v)", "Any k series of each group, the same ones at every step; a quick sample of a large result."},
	"limit_ratio":  {"limit_ratio [by|without (labels)] (r, v)", "A share r (0 to 1) of the series of each group, chosen by their labels; -r keeps the others."},
	"quantile":     {"quantile [by|without (labels)] (φ, v)", "The φ-quantile (0 to 1) over each group."},
	"count_values": {"count_values [by|without (labels)] (label, v)", "Number of series with each value, the value in label."},
}

// Docs lists the functions and aggregations WeManageIt's PromQL runs, with
// their editor help, sorted by name.
func Docs() []FuncDoc {
	var out []FuncDoc
	for name := range functions {
		d := funcDocs[name]
		out = append(out, FuncDoc{Name: name, Signature: d[0], Doc: d[1], Kind: "function"})
	}
	for name := range aggregators {
		d := funcDocs[name]
		out = append(out, FuncDoc{Name: name, Signature: d[0], Doc: d[1], Kind: "aggregation"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
