//go:build !amd64 || !goexperiment.simd

package jsonmend

func clearAVXUpperBits() {}

func validFastPath(_ []byte, _ int) (bool, bool) {
	return false, false
}

func tryFastValidOrTruncatedSIMD(_, _ []byte, _ string, _ bool, _ int, _ *resumeHint) ([]byte, string, fastScanStatus, bool) {
	return nil, "", fastFallback, false
}

func canBulkCommitPrefixArch(prefix []byte, maxDepth int) (int, bool) {
	return canBulkCommitPrefixScalar(prefix, maxDepth)
}

func scanValidStringOrEOF(src []byte, i int) (int, strScanKind) {
	return scanValidStringOrEOFSWAR(src, i)
}

func scanDoubleStringRepair(src []byte, i int) (int, strScanKind) {
	return scanValidStringOrEOFSWAR(src, i)
}

func scanSingleStringFast(src []byte, i int) int {
	return scanSingleStringFastSWAR(src, i)
}

func scanSafeDoubleASCII(src []byte, i int) int {
	return scanSafeDoubleASCIISWAR(src, i)
}

func scanSafeSingleASCII(src []byte, i int) int {
	return scanSafeSingleASCIISWAR(src, i)
}

func skipWSSlow(src []byte, i int) int {
	return skipWSSlowSWAR(src, i)
}
