package main

import "math"

// thin re-exports so the histogram code stays readable.
func mathLog(x float64) float64 { return math.Log(x) }
func mathExp(x float64) float64 { return math.Exp(x) }
