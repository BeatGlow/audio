package sid

// combFits holds the fitted parameters of [CombineFitted], per model and
// Sel* combination (W: fit to black-box OSC3 reads of libresidfp 1.3.0; the
// method is in combine.go). A threshold of -1 is below any pressure, so the
// line is always 0.
var combFits = [2][16]combFit{
	Model6581: {
		SelTriangle | SelSawtooth:            {up: 0.0744, dn: 0.1033, r: 12.9785, t: [12]float64{0.120827, 0.120827, 0.120827, 0.120827, 0.120827, 0.156119, 0.156059, 0.155855, 0.150505, 0.967139, 0.609227, 0.0629206}},
		SelTriangle | SelPulse:               {up: 0.9657, dn: 0.8761, r: 1.2220, t: [12]float64{2.91382, 2.91382, 2.91382, 2.91382, 2.91382, 2.90684, 2.85638, 2.79435, 2.72413, 2.67458, 2.59491, 2.5003}},
		SelSawtooth | SelPulse:               {up: 1.0353, dn: 0.9936, r: 1.0624, t: [12]float64{3.87688, 3.87688, 3.87688, 3.87688, 3.87688, 3.79968, 3.93051, 3.93069, 4.043, 3.99946, 3.94996, 3.90572}},
		SelTriangle | SelSawtooth | SelPulse: {up: 0.9998, dn: 0.7660, r: 0.3019, t: [12]float64{1.05257, 1.05257, 1.05257, 1.05257, 1.05257, 0.947542, 0.867122, 0.805555, 0.708429, 0.653255, 0.420106, 1.98762}},
		SelPulse | SelNoise:                  {up: 0.898, dn: 0.836, r: 1.096, t: [12]float64{3.40654, 3.40654, 3.40654, 3.40654, 3.40654, 3.36082, 3.48117, 3.33619, 3.33113, 3.31386, 3.28862, 3.23956}},
	},
	Model8580: {
		SelTriangle | SelSawtooth:            {up: 0.6076, dn: 0.0363, r: 2.7156, t: [12]float64{1.38832, 1.38832, 1.38832, 1.38832, 1.38832, 1.25162, 1.22205, 1.32476, 1.03894, 1.03696, 0.536955, 0.0376362}},
		SelTriangle | SelPulse:               {up: 0.9066, dn: 0.6749, r: 1.3382, t: [12]float64{2.3411, 2.3411, 2.3411, 2.3411, 2.3411, 2.30601, 2.26248, 2.19498, 2.13133, 2.05765, 1.97272, 1.88283}},
		SelSawtooth | SelPulse:               {up: 0.9966, dn: 0.6837, r: 1.1927, t: [12]float64{2.42604, 2.42604, 2.42604, 2.42604, 2.42604, 2.34629, 2.23009, 2.15332, 2.03947, 1.94614, 1.83325, 1.71924}},
		SelTriangle | SelSawtooth | SelPulse: {up: 1.0772, dn: 0.7017, r: 1.6235, t: [12]float64{2.71029, 2.71029, 2.71029, 2.71029, 2.71029, 2.51642, 2.52874, 2.44608, 2.34517, 2.21678, 2.09378, 1.9399}},
		// -1: the fit puts line 4 always low, and lines 0 to 3 copy line 4
		// (noise grounds them anyway).
		SelPulse | SelNoise: {up: 0.986, dn: 0.697, r: 1.421, t: [12]float64{-1, -1, -1, -1, -1, 2.25743, 2.07343, 2.12625, 2.04849, 2.02064, 1.90700, 1.86961}},
	},
}
