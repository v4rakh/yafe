package engine

import "time"

// Environment variables injected into steps
const (
	EnvYafeState  = "YAFE_STATE"
	EnvYafeOutput = "YAFE_OUTPUT"

	// envStepOutputPrefix names the variables that carry referenced step outputs
	envStepOutputPrefix = "YAFE_STEP_OUTPUT_"
)

// State directory constants
const (
	stateDirPrefix = "yafe-"
	outputsDirName = "_outputs"
	toolsDirName   = "_tools"
	tmpDirName     = "_tmp"
	maxOutputLine  = 128 << 10 // bytes of a line in a step's output file, Linux's limit for one environment variable
)

// Tool constants
const (
	defaultRetries = 1
	maxToolSize    = 1 << 30 // bytes of an extracted tool
)

// Shell step constants
const (
	defaultShell   = "bash"
	shellShebang   = "/usr/bin/env"
	defaultPath    = "/usr/bin:/bin" // searched by env and the shells without PATH
	toolFileMode   = 0700
	scriptFileMode = 0700 // scripts contain resolved secrets
	dirMode        = 0750
	fileMode       = 0600
)

// Processes left running by steps
const (
	leftoverWaitTime     = 5 * time.Second // wait for them to stop, and for their remaining output
	leftoverPollInterval = 20 * time.Millisecond
)

// Script file naming
const (
	scriptPrefix = "flow-%d-%s-"
	scriptSuffix = "*.sh"
)

// Secret masking
const (
	secretMask = "***"
)
