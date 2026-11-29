package main

import "runtime"

func runtimeWindows() bool { return runtime.GOOS == "windows" }
