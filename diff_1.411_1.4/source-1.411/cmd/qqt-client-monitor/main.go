package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"qqtang/internal/clientlongsession"
)

func main() {
	c := clientlongsession.Config{}
	flag.StringVar(&c.Root, "root", "", "Explicit client installation; only its exact runtime/client-patched/Client.exe is observed")
	flag.StringVar(&c.Output, "output", "", "Exact NEW session directory; existing directories are refused")
	flag.DurationVar(&c.Duration, "duration", 4*time.Hour, "Maximum waiting and observation time (<=12h)")
	flag.DurationVar(&c.Interval, "interval", 5*time.Second, "Sample interval (5s..1m)")
	flag.BoolVar(&c.NativeCounter, "native-counter", false, "Read pinned PPP native pending-send counters (not receive/loss evidence)")
	flag.StringVar(&c.InternalDir, "internal-dir", "", "Optional numeric UI TSV directory inside the new session")
	flag.StringVar(&c.SessionToken, "session-token", "", "Optional 32 lower-case hex UI session association token")
	flag.StringVar(&c.MarkFile, "mark-file", "", "Optional fixed-label input; default session/mark.flag")
	flag.StringVar(&c.StopFile, "stop-file", "", "Optional stop flag; default session/stop.flag")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := clientlongsession.Run(ctx, c, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "observer:", err)
		os.Exit(1)
	}
}
