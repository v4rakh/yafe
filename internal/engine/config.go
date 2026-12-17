package engine

import (
	"context"
	golog "log"
	"os"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/sethvargo/go-envconfig/v2"
)

type ConfigLogging struct {
	Encoding              ConfigLogEncoding    `env:"LOGGING_ENCODING,default=console"`
	EncodingColorize      bool                 `env:"LOGGING_ENCODING_COLORIZE,default=true"`
	EncodingErrorKey      string               `env:"LOGGING_ENCODING_ERROR_KEY,default=error"`
	EncodingFuncKey       string               `env:"LOGGING_ENCODING_FUNC_KEY,default=func"`
	EncodingLevelKey      string               `env:"LOGGING_ENCODING_LEVEL_KEY,default=level"`
	EncodingMessageKey    string               `env:"LOGGING_ENCODING_MESSAGE_KEY,default=msg"`
	EncodingStacktraceKey string               `env:"LOGGING_ENCODING_STACKTRACE_KEY,default=stacktrace"`
	EncodingTimeEncoder   ConfigLogTimeEncoder `env:"LOGGING_ENCODING_TIME_ENCODER,default=iso8601"`
	EncodingTimeKey       string               `env:"LOGGING_ENCODING_TIME_KEY,default=ts"`
	Level                 string               `env:"LOGGING_LEVEL,default=info"`
}

// ConfigureLogger configures the global zerolog logger based on environment variables.
// This should be called once at application startup.
func ConfigureLogger(ctx context.Context) {
	var err error

	var cfg ConfigLogging
	if err = envconfig.Process(ctx, &cfg); err != nil {
		golog.Fatalf("Cannot load logging configuration from environment. Reason: %v", err)
	}

	var level zerolog.Level
	if level, err = zerolog.ParseLevel(cfg.Level); err != nil {
		golog.Fatalf("Cannot parse logging level: %v", err)
	}
	zerolog.SetGlobalLevel(level)

	zerolog.CallerFieldName = cfg.EncodingFuncKey
	zerolog.ErrorFieldName = cfg.EncodingErrorKey
	zerolog.ErrorStackFieldName = cfg.EncodingStacktraceKey
	zerolog.LevelFieldName = cfg.EncodingLevelKey
	zerolog.MessageFieldName = cfg.EncodingMessageKey
	zerolog.TimestampFieldName = cfg.EncodingTimeKey

	var timeEncoders = map[ConfigLogTimeEncoder]string{
		ConfigLogTimeEncoderEpoch:       zerolog.TimeFormatUnix,
		ConfigLogTimeEncoderEpochmillis: zerolog.TimeFormatUnixMs,
		ConfigLogTimeEncoderEpochnanos:  zerolog.TimeFormatUnixNano,
		ConfigLogTimeEncoderIso8601:     "2006-01-02T15:04:05-0700",
		ConfigLogTimeEncoderRfc3339:     time.RFC3339,
		ConfigLogTimeEncoderRfc3339nano: time.RFC3339Nano,
	}
	if enc, ok := timeEncoders[cfg.EncodingTimeEncoder]; ok {
		zerolog.TimeFieldFormat = enc
	}

	if ConfigLogEncodingJson == cfg.Encoding {
		log.Logger = zerolog.New(os.Stdout).With().Timestamp().Caller().Logger().Hook(telemetry.LogHook{})
	} else {
		log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: zerolog.TimeFieldFormat, NoColor: !cfg.EncodingColorize}).With().Timestamp().Caller().Logger().Hook(telemetry.LogHook{})
	}
}
