package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/operatorcontrol"
	"github.com/abevz/dibs/internal/runoutput"
	"github.com/mattn/go-isatty"
)

// Leave room for SIGTERM and then group-wide SIGKILL before the daemon
// can grant a replacement lease.
const (
	runStopGrace  = 250 * time.Millisecond
	runKillMargin = 100 * time.Millisecond
)

const issueRunUsage = "Usage: dibs issue run <issue-id> [--actor <name>] [--ttl <seconds>] [--require-complete] [--operator-control] [--operator-override --reason <text>] [--close-resolution done|cancelled] [--branch <name>] [--pr-url <url>] [--commit-sha <sha>] [--note <text>] [--invocation-mode interactive|scheduled|unknown] [--publish] -- <command> [args...]\n" + lifecycleHint +
	"\nOwns claim -> heartbeat -> close/handoff around a single subprocess; the child receives the lease token in its environment, never in argv. On exit 0, closes with --close-resolution (default done) unless the child requested handoff with dibs hooks handoff --note 'HANDOFF: <next steps>'. On any other exit, Ctrl-C, or missing explicit completion, records recovery context and retains the lease until its TTL; deliberate handoff remains an explicit action. On confirmed lease ownership loss (heartbeat rejected with lease_expired, or the lease window closing without proof), the child is terminated and the CLI exits non-zero with lease_expired without sending a close request."

// runIssueRun claims issueID, execs the given command with the lease
// exported as environment variables, heartbeats in the background for the
// duration of the run, and closes or preserves the lease based on how the
// command exited. If the background heartbeat proves lease ownership was
// lost, the child is terminated and no close or handoff is sent: the run
// returns a distinct lease_expired error instead. See issueRunUsage for the
// full contract.
func (app *App) runIssueRun(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Fprintln(app.stdout, issueRunUsage)
		return nil
	}

	sepIdx := -1
	for i, a := range args {
		if a == "--" {
			sepIdx = i
			break
		}
	}
	if sepIdx == -1 {
		return usageErr(issueRunUsage, "missing -- separator before the command to run")
	}
	flagArgs := args[:sepIdx]
	cmdArgs := args[sepIdx+1:]
	if len(cmdArgs) == 0 {
		return usageErr(issueRunUsage, "no command given after --")
	}
	if len(flagArgs) < 1 {
		return usageErr(issueRunUsage, "")
	}

	issueID := flagArgs[0]
	actor := ""
	ttl := 900
	closeResolution := "done"
	var branch, prURL, commitSHA, note string
	invocationMode := ""
	requireComplete := false
	publish := false
	controlEnabled := false
	operatorOverride := false
	overrideReason := ""

	for i := 1; i < len(flagArgs); i++ {
		switch flagArgs[i] {
		case "--actor":
			if i+1 < len(flagArgs) {
				actor = flagArgs[i+1]
				i++
			}
		case "--ttl":
			if i+1 < len(flagArgs) {
				fmt.Sscanf(flagArgs[i+1], "%d", &ttl)
				i++
			}
		case "--close-resolution":
			if i+1 < len(flagArgs) {
				closeResolution = flagArgs[i+1]
				i++
			}
		case "--branch":
			if i+1 < len(flagArgs) {
				branch = flagArgs[i+1]
				i++
			}
		case "--pr-url":
			if i+1 < len(flagArgs) {
				prURL = flagArgs[i+1]
				i++
			}
		case "--commit-sha":
			if i+1 < len(flagArgs) {
				commitSHA = flagArgs[i+1]
				i++
			}
		case "--note":
			if i+1 < len(flagArgs) {
				note = flagArgs[i+1]
				i++
			}
		case "--invocation-mode":
			if i+1 < len(flagArgs) {
				invocationMode = flagArgs[i+1]
				i++
			}
		case "--require-complete":
			requireComplete = true
		case "--operator-control":
			controlEnabled = true
		case "--operator-override":
			operatorOverride = true
		case "--reason":
			if i+1 < len(flagArgs) {
				overrideReason = flagArgs[i+1]
				i++
			}
		case "--publish":
			publish = true
		default:
			return usageErr(issueRunUsage, fmt.Sprintf("unknown flag: %s", flagArgs[i]))
		}
	}
	if closeResolution != "done" && closeResolution != "cancelled" {
		return usageErr(issueRunUsage, "--close-resolution must be done or cancelled")
	}
	if ttl <= 0 {
		return usageErr(issueRunUsage, "--ttl must be positive")
	}
	redactExtra, err := runoutput.CompileRedactRegex(config.EnvOrDefault("DIBS_REDACT_REGEX", ""))
	if err != nil {
		return argumentError("invalid DIBS_REDACT_REGEX: expected a valid Go regular expression")
	}
	operatorToken, err := claimOperatorToken(operatorOverride, overrideReason)
	if err != nil {
		return err
	}
	markerDir, err := os.MkdirTemp("", "dibs-run-*")
	if err != nil {
		return fmt.Errorf("create run marker directory: %w", err)
	}
	defer os.RemoveAll(markerDir)
	holder, err := app.resolveActor(actor)
	if err != nil {
		return usageErr(issueRunUsage, err.Error())
	}
	if invocationMode != "" {
		normalized, nerr := core.NormalizeInvocationMode(invocationMode)
		if nerr != nil {
			return usageErr(issueRunUsage, nerr.Error())
		}
		invocationMode = normalized
	}
	if publish {
		if err := requireGitHubExternalKey(ctx, c, issueID); err != nil {
			return err
		}
	}

	var gate operatorcontrol.Gate
	var controlReq core.ControlStatusRequest
	cwd, checkoutErr := os.Getwd()
	if checkoutErr == nil {
		controlReq.WorktreePath, checkoutErr = controlCheckoutRoot(ctx, cwd)
	}
	if controlEnabled {
		if checkoutErr != nil {
			return checkoutErr
		}
		if controlReq.WorktreePath == "" {
			return argumentError("--operator-control requires a registered Git checkout")
		}
		gate, err = app.localControlGate(c)
		if err != nil {
			return err
		}
	}

	// session_id is advisory process metadata for watch, not an ownership key.
	// The PID belongs to this supervisor, which maintains the lease heartbeat.
	sessionID := ""
	if host, hostErr := os.Hostname(); hostErr == nil {
		sessionID = fmt.Sprintf("dibs-run:v1:%s:%d", host, os.Getpid())
	}
	claimReq := core.ClaimRequest{
		Holder: holder, TTLSeconds: ttl, SessionID: sessionID, InvocationMode: invocationMode,
		WorktreePath: controlReq.WorktreePath, OperatorOverride: operatorOverride, OverrideReason: overrideReason,
		OperationID: newOperationID(),
	}
	journalPath, previous, err := journalClaimOperation(issueID, claimReq)
	if err != nil {
		return err
	}
	if operatorOverride {
		c.SetOperatorToken(operatorToken)
	}
	claim, err := c.ClaimIssueWithRequest(ctx, issueID, claimReq)
	if operatorOverride {
		c.SetOperatorToken("")
	}
	if err != nil {
		var rejection *client.ClientError
		if errors.As(err, &rejection) {
			restoreJournaledOperationID(journalPath, previous)
			return err
		}
		fmt.Fprintln(app.stderr, "claim outcome is unconfirmed; it may already have committed.")
		fmt.Fprintf(app.stderr, "journaled at: %s\n", journalPath)
		if claimReq.WorktreePath == "" {
			fmt.Fprintf(app.stderr, "retry safely: dibs issue claim %s --retry-last --token-file <writable-path>\n", issueID)
		} else {
			fmt.Fprintf(app.stderr, "dibs issue claim %s --retry-last cannot reproduce worktree_path %q; verify the lease before retrying.\n", issueID, claimReq.WorktreePath)
		}
		return err
	}
	if app.jsonOutput {
		fmt.Fprintf(app.stderr, "Claimed %s (version %d, expires %s)\n", issueID, claim.Version, claim.ExpiresAt)
	} else {
		fmt.Fprintf(app.stdout, "Claimed %s (version %d, expires %s)\n", issueID, claim.Version, claim.ExpiresAt)
	}

	app.printRecoveryContext(claim.LastHandoff, claim.Evidence)
	heartbeatInterval := time.Duration(ttl) * time.Second / 3

	// knownExpiry is the last deadline the daemon gave us, from the claim or
	// a successful heartbeat. Transient heartbeat failures may be retried only
	// while now < knownExpiry; once that window closes without proof,
	// ownership is treated as lost and the child is stopped.
	knownExpiry, err := time.Parse(time.RFC3339, claim.ExpiresAt)
	if err != nil {
		return fmt.Errorf("issue run: invalid claim lease expiry: %w", err)
	}

	if controlEnabled {
		controlReq.IssueID = issueID
		controlReq.LeaseToken = claim.LeaseToken
		controlReq.LeaseGeneration = claim.LeaseGeneration
		status, err := enrollControl(ctx, c, gate, controlReq)
		if err != nil {
			releaseErr := c.ReleaseLease(context.Background(), issueID, claim.LeaseToken, claim.LeaseGeneration)
			if releaseErr != nil {
				path, saveErr := saveRunRecovery(issueID, claim)
				if saveErr == nil {
					fmt.Fprintf(app.stderr, "Recovery: private token file %q, generation %d\n", path, claim.LeaseGeneration)
				}
				return errors.Join(err, releaseErr, saveErr)
			}
			return fmt.Errorf("enroll operator control: %w", err)
		}
		if status.Ref != nil {
			fmt.Fprintf(app.stderr, "issue run: operator control %s is active\n", status.Control)
		}
	}
	var lastStop int64
	observe := func(ctx context.Context, result core.HeartbeatResponse, expiry time.Time) error {
		if controlEnabled {
			if err := gate.Heartbeat(ctx, controlReq, result, expiry); err != nil {
				return err
			}
		}
		if result.Control == core.ControlStop && result.Ref != nil && result.Ref.Revision > lastStop {
			fmt.Fprintln(app.stderr, "issue run: operator stop pending; lease renewal is suspended")
			lastStop = result.Ref.Revision
		}
		return nil
	}

	// childCtx lets the heartbeat goroutine cancel the child the moment
	// ownership is lost; exec.CommandContext turns that cancel into SIGTERM
	// followed by a bounded WaitDelay kill.
	childCtx, childCancel := context.WithCancel(ctx)
	defer childCancel()

	// lostCh carries the confirmed ownership-loss error to the run loop. It is
	// buffered so the heartbeat goroutine never blocks on delivery; the run
	// loop drains it once more after joining the goroutine so a loss that
	// raced with child completion still wins over close/handoff.
	lostCh := make(chan *client.ClientError, 1)

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()

	var hbWG sync.WaitGroup
	hbWG.Add(1)
	go func() {
		defer hbWG.Done()
		knownExpiry = app.runHeartbeat(hbCtx, c, issueID, claim.LeaseToken, claim.LeaseGeneration, ttl, heartbeatInterval, knownExpiry, childCancel, lostCh, observe)
	}()

	cmd := exec.CommandContext(childCtx, cmdArgs[0], cmdArgs[1:]...)
	// A separate process group cannot safely read the foreground terminal.
	// Leave stdin nil for EOF there, but forward pipes and redirected files.
	if !isatty.IsTerminal(app.stdin.Fd()) {
		cmd.Stdin = app.stdin
	}
	stdoutTail := runoutput.NewTailBuffer(runoutput.DefaultMaxStreamBytes)
	stderrTail := runoutput.NewTailBuffer(runoutput.DefaultMaxStreamBytes)
	stdoutDest := app.stdout
	if app.jsonOutput {
		stdoutDest = app.stderr
	}
	cmd.Stdout = io.MultiWriter(stdoutDest, stdoutTail)
	cmd.Stderr = io.MultiWriter(app.stderr, stderrTail)
	// Isolate the launched workload from dibs's own process group. Cancelling
	// only the shell leader can otherwise leave its current child running and
	// prevent the shell from observing SIGTERM until WaitDelay kills it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = append(canonicalRunEnvironment(os.Environ()),
		"DIBS_LEASE_TOKEN="+claim.LeaseToken,
		fmt.Sprintf("DIBS_LEASE_GENERATION=%d", claim.LeaseGeneration),
		"DIBS_ATTEMPT_ID="+claim.AttemptID,
		"DIBS_ISSUE_ID="+issueID,
		fmt.Sprintf("DIBS_EXPECTED_VERSION=%d", claim.Version),
		"DIBS_COMPLETION_FILE="+filepath.Join(markerDir, "complete"),
		"DIBS_HANDOFF_FILE="+filepath.Join(markerDir, "handoff"),
	)
	// exec.CommandContext's default cancellation is an immediate SIGKILL of
	// only the process leader. Signal the isolated workload group so shells and
	// their current children all get the same graceful-stop request.
	cmd.Cancel = func() error {
		return signalCommandProcessGroup(cmd, syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second

	runErrCh := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		runErrCh <- err
	} else {
		go func() { runErrCh <- cmd.Wait() }()
	}

	var runErr error
	var lossErr *client.ClientError
	select {
	case runErr = <-runErrCh:
	case lossErr = <-lostCh:
		// A retired, quiescent terminal can stay open. For a cancelled
		// workload, bound graceful shutdown by the last proven deadline:
		// WaitDelay alone could leave a TERM-resistant group working past it.
		hbWG.Wait()
		if childCtx.Err() != nil {
			kill := time.NewTimer(time.Until(knownExpiry) - runKillMargin)
			select {
			case runErr = <-runErrCh:
				kill.Stop()
			case <-kill.C:
				_ = signalCommandProcessGroup(cmd, syscall.SIGKILL)
				runErr = <-runErrCh
			}
		} else {
			runErr = <-runErrCh
		}
	}
	// WaitDelay can force the process leader to exit while a descendant that
	// ignored SIGTERM remains in the isolated group. Ensure no such descendant
	// survives a cancelled run.
	var cleanupErr error
	if childCtx.Err() != nil {
		cleanupErr = signalCommandProcessGroup(cmd, syscall.SIGKILL)
		if errors.Is(cleanupErr, os.ErrProcessDone) {
			cleanupErr = nil
		}
	}

	// Stop the heartbeat and wait for it to return so no heartbeat goroutine
	// survives command exit.
	hbCancel()
	hbWG.Wait()

	// Final race-free check: the heartbeat goroutine has stopped, so if it
	// detected ownership loss it already queued the error before returning. A
	// loss that raced with a clean child exit still wins over close/handoff.
	select {
	case lossErr = <-lostCh:
	default:
	}

	if lossErr != nil {
		if cleanupErr != nil {
			return fmt.Errorf("%w; process-group cleanup failed: %v", lossErr, cleanupErr)
		}
		return lossErr
	}
	if cleanupErr != nil {
		return fmt.Errorf("clean up cancelled issue run process group: %w", cleanupErr)
	}

	if controlEnabled {
		checkCtx, cancel := context.WithTimeout(context.Background(), controlLookupTimeout)
		_, err := c.ControlStatus(checkCtx, controlReq)
		cancel()
		var controlErr *client.ClientError
		if errors.As(err, &controlErr) && controlErr.Code == core.ErrControlStopped {
			return controlErr
		}
	}

	background := context.Background()
	childExitedCleanly := runErr == nil

	var completion completionMarker
	var handoff *handoffMarker
	var markerErr error
	if runErr == nil {
		completion, handoff, markerErr = readRunMarkers(markerDir, requireComplete)
		runErr = markerErr
	}
	var safePointErr error
	if runErr == nil {
		safePointErr = app.checkCompletionSafePoint(background, c, issueID, claim.LeaseGeneration)
		runErr = safePointErr
	}
	var finalizationErr error
	if runErr == nil && handoff != nil {
		req := core.HandoffRequest{
			LeaseToken: claim.LeaseToken, LeaseGeneration: claim.LeaseGeneration,
			Note: handoff.Note, Reason: handoff.Reason, GitContext: handoffGitContext(ctx),
			InvocationMode: invocationMode, OperationID: newOperationID(),
		}
		result, err := retryRunFinalization(ctx, knownExpiry, func(attempt context.Context) (core.HandoffResponse, error) {
			return c.HandoffLeaseWithOperation(attempt, issueID, req)
		})
		if err == nil {
			if app.jsonOutput {
				return json.NewEncoder(app.stdout).Encode(result)
			}
			app.printRecoveryContext(nil, result.Evidence)
			fmt.Fprintf(app.stdout, "Handoff note recorded: %s\nLease released.\n", result.Note.ID)
			return nil
		}
		finalizationErr = fmt.Errorf("command succeeded but handoff failed: %w", err)
	} else if runErr == nil {
		// The child may have updated metadata. The daemon checks the live
		// lease token, generation and expiry inside the close transaction.
		req := core.CloseIssueRequest{
			Resolution:      closeResolution,
			Branch:          cmp.Or(completion.Branch, branch),
			PRURL:           cmp.Or(completion.PRURL, prURL),
			CommitSHA:       cmp.Or(completion.CommitSHA, commitSHA),
			ExpectedVersion: core.LatestIssueVersion,
			LeaseToken:      claim.LeaseToken,
			LeaseGeneration: claim.LeaseGeneration,
			Actor:           holder,
			Note:            cmp.Or(completion.Note, note),
			InvocationMode:  invocationMode,
			OperationID:     newOperationID(),
		}
		result, err := retryRunFinalization(ctx, knownExpiry, func(attempt context.Context) (core.CloseIssueResult, error) {
			return c.CloseIssue(attempt, issueID, req)
		})
		if err == nil {
			return app.printRunClose(background, c, result, issueID, claim.LeaseToken, publish)
		}
		finalizationErr = fmt.Errorf("command succeeded but close failed: %w", err)
	}
	if finalizationErr != nil {
		var rejected *client.ClientError
		if errors.As(finalizationErr, &rejected) && (rejected.Code == core.ErrLeaseExpired || rejected.Code == core.ErrControlStopped) {
			return rejected
		}
		runErr = finalizationErr
	}

	exitCode := 1
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	handoffNote := fmt.Sprintf("HANDOFF: issue run command failed (exit %d)", exitCode)
	if markerErr != nil {
		handoffNote = "HANDOFF: " + markerErr.Error()
	}
	if ctx.Err() != nil {
		handoffNote = "HANDOFF: issue run cancelled"
	}
	// Child failure is not an intentional release. Preserve the bounded lease
	// so another ready-loop cannot overtake the holder's real handoff.
	secrets := map[string]string{
		"DIBS_LEASE_TOKEN":    claim.LeaseToken,
		"DIBS_OPERATOR_TOKEN": config.EnvOrDefault("DIBS_OPERATOR_TOKEN", ""),
	}
	if safePointErr != nil && ctx.Err() == nil {
		handoffNote = "HANDOFF: completion refused after the command exited successfully. " +
			runoutput.RedactSecrets(safePointErr.Error(), secrets, redactExtra)
	}
	if finalizationErr != nil {
		// A lost reply can also mean the mutation already committed.
		handoffNote = "HANDOFF: " + runoutput.RedactSecrets(finalizationErr.Error(), secrets, redactExtra)
		handoffNote += "\nRecovery pending; verify issue and lease status before retrying; heartbeat stopped."
	} else {
		handoffNote += "\nRecovery pending; lease retained until TTL; heartbeat stopped."
	}
	handoffNote += runoutput.RedactSecrets(runWorkContext(), secrets, redactExtra)
	noteBody := handoffNote
	childExitCode := exitCode
	if childExitedCleanly {
		childExitCode = 0
	}
	if tail := runoutput.FormatFailureTail(childExitCode, stdoutTail, stderrTail,
		runoutput.DefaultMaxStreamBytes, runoutput.DefaultMaxStreamLines, secrets, redactExtra); tail != "" {
		noteBody = strings.TrimRight(handoffNote, "\n") + "\n\n" + tail
	}
	tokenPath, recoveryErr := saveRunRecovery(issueID, claim)
	if recoveryErr != nil {
		fmt.Fprintf(app.stderr, "issue run: could not save private recovery token: %v\n", recoveryErr)
	}
	if _, noteErr := c.CreateNoteWithMode(background, issueID, holder, noteBody, invocationMode); noteErr != nil {
		fmt.Fprintf(app.stderr, "issue run: could not record recovery note: %v\n", noteErr)
	}
	fmt.Fprintf(app.stderr, "issue run: %s\n", handoffNote)
	if tokenPath != "" {
		fmt.Fprintf(app.stderr, "Recovery: if the lease is still active, set DIBS_LEASE_TOKEN_FILE=%q and run dibs issue handoff %s --lease-generation %d --note 'HANDOFF: <verified work and next steps>' before expiry. Metadata: %s\n", tokenPath, issueID, claim.LeaseGeneration, strings.TrimSuffix(tokenPath, "lease-token")+"recovery.json")
	}
	if exitCode < 1 {
		exitCode = 1
	}

	return exitStatus(exitCode)
}

// A marker requests one outcome. Only the supervisor mutates the lease,
// after the child has exited and the final safe point has been checked.
func readRunMarkers(dir string, requireComplete bool) (completionMarker, *handoffMarker, error) {
	var empty completionMarker
	entries, err := os.ReadDir(dir)
	if err != nil {
		return empty, nil, errors.New("cannot inspect run markers")
	}
	if len(entries) == 0 {
		if requireComplete {
			return empty, nil, errors.New("agent run ended without explicit completion")
		}
		return empty, nil, nil
	}
	if len(entries) != 1 {
		return empty, nil, errors.New("conflicting run markers")
	}
	entry := entries[0]
	if !entry.Type().IsRegular() || (entry.Name() != "complete" && entry.Name() != "handoff") {
		return empty, nil, errors.New("invalid run marker file")
	}
	f, err := os.Open(filepath.Join(dir, entry.Name()))
	if err != nil {
		return empty, nil, errors.New("cannot open run marker")
	}
	defer f.Close()
	const maxMarkerBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxMarkerBytes+1))
	if err != nil || len(data) > maxMarkerBytes || !utf8.Valid(data) {
		return empty, nil, errors.New("unreadable run marker")
	}
	if entry.Name() == "complete" {
		completion, err := parseCompletionMarker(data)
		if err != nil || (string(data) != "done\n" && completion == empty) {
			return empty, nil, errors.New("invalid completion marker")
		}
		return completion, nil, nil
	}
	var marker handoffMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		// Earlier hooks wrote the note as a JSON string.
		if json.Unmarshal(data, &marker.Note) != nil {
			return empty, nil, errors.New("invalid handoff marker")
		}
	}
	if core.ValidateHandoffRequest(core.HandoffRequest{Note: marker.Note, Reason: marker.Reason}) != nil {
		return empty, nil, errors.New("invalid handoff marker")
	}
	return empty, &marker, nil
}

// Each caller constructs one immutable request, including its operation ID.
// Bound retries even on a long lease so a sustained outage leaves recovery time.
func retryRunFinalization[T any](ctx context.Context, expiry time.Time, send func(context.Context) (T, error)) (T, error) {
	if limit := time.Now().Add(6 * time.Second); limit.Before(expiry) {
		expiry = limit
	}
	ctx, cancel := context.WithDeadline(ctx, expiry)
	defer cancel()
	delay := 100 * time.Millisecond
	var zero T
	for {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if !time.Now().Before(expiry) {
			return zero, context.DeadlineExceeded
		}
		attempt, stop := context.WithTimeout(ctx, 2*time.Second)
		result, err := send(attempt)
		stop()
		var rejection *client.ClientError
		if err == nil || (errors.As(err, &rejection) && rejection.Code != "internal_error") {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, err
		case <-time.After(delay):
			delay = min(2*delay, time.Second)
		}
	}
}

func (app *App) printRunClose(background context.Context, c *client.Client, result core.CloseIssueResult, issueID, token string, publish bool) error {
	var publication *publishResult
	if publish {
		outcome := publishAfterClose(background, c, issueID, token)
		publication = &outcome
	}
	if app.jsonOutput {
		var encodeErr error
		if publication != nil {
			encodeErr = json.NewEncoder(app.stdout).Encode(struct {
				core.CloseIssueResult
				Publish *publishResult `json:"publish"`
			}{result, publication})
		} else {
			encodeErr = json.NewEncoder(app.stdout).Encode(result)
		}
		if encodeErr != nil {
			return encodeErr
		}
		if publication != nil && !publication.OK {
			app.printPublishResult(*publication, issueID)
		}
		return nil
	}
	fmt.Fprintln(app.stdout, "Issue closed.")
	if publication != nil {
		app.printPublishResult(*publication, issueID)
	}
	return nil
}

func signalCommandProcessGroup(cmd *exec.Cmd, signal syscall.Signal) error {
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(-cmd.Process.Pid, signal); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return nil
}

// runHeartbeat heartbeats the lease until ownership is lost, the known lease
// window closes without proof of ownership, or ctx is cancelled. On confirmed
// loss it terminates the child (stopChild) and reports a distinct
// ownership-loss error on lostCh before returning, so the run loop can join it
// and never close after ownership moved.
func (app *App) runHeartbeat(ctx context.Context, c *client.Client, issueID, leaseToken string, leaseGeneration int64, ttlSeconds int, interval time.Duration, knownExpiry time.Time, stopChild func(), lostCh chan<- *client.ClientError, observe func(context.Context, core.HeartbeatResponse, time.Time) error) time.Time {
	const initialRetryDelay = time.Second
	const maxRetryDelay = 5 * time.Second

	reportLoss := func(detail string) {
		stopChild()
		lostCh <- &client.ClientError{Code: core.ErrLeaseExpired, Message: "lease ownership lost: " + detail}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// A refused renewal leaves the existing lease intact. Reserve time
	// for process-group shutdown without changing the finalization deadline.
	renewBy := knownExpiry
	accept := func(result core.HeartbeatResponse) bool {
		bounded, cancel := context.WithDeadline(ctx, renewBy)
		defer cancel()
		if err := observe(bounded, result, knownExpiry); err != nil {
			if ctx.Err() == nil {
				stopChild()
				lostCh <- &client.ClientError{Code: "control_check_failed", Message: "could not persist trusted operator control state"}
			}
			return false
		}
		return true
	}
	retryDelay := initialRetryDelay
	attempt := func() bool {
		operationID := newOperationID()
		ambiguous := false
		for {
			if ctx.Err() != nil {
				return false
			}
			if !time.Now().Before(renewBy) {
				reportLoss("known lease window closed before a fresh heartbeat proved ownership")
				return false
			}
			requestCtx, cancel := context.WithDeadline(ctx, renewBy)
			result, err := c.HeartbeatLeaseStatus(requestCtx, issueID, core.HeartbeatRequest{
				LeaseToken: leaseToken, LeaseGeneration: leaseGeneration,
				TTLSeconds: ttlSeconds, OperationID: operationID,
			})
			cancel()
			if err == nil {
				if ambiguous {
					// This exact-ID response may be an old committed outcome. It
					// resolves ambiguity but says nothing about current ownership.
					operationID = newOperationID()
					ambiguous = false
					continue
				}
				parsed, perr := time.Parse(time.RFC3339, result.ExpiresAt)
				if perr != nil || !time.Now().Before(parsed) {
					reportLoss("fresh heartbeat returned no future lease deadline")
					return false
				}
				knownExpiry, renewBy = parsed, parsed
				retryDelay = initialRetryDelay
				return accept(result)
			}
			if ctx.Err() != nil {
				return false
			}
			var clientErr *client.ClientError
			if errors.As(err, &clientErr) && clientErr.Code == core.ErrControlStopped {
				renewBy = knownExpiry.Add(-min(runStopGrace+runKillMargin, interval/2))
				check, cancel := context.WithDeadline(ctx, renewBy)
				status, statusErr := c.ControlStatus(check, core.ControlStatusRequest{
					IssueID: issueID, LeaseToken: leaseToken, LeaseGeneration: leaseGeneration,
				})
				cancel()
				if ctx.Err() != nil {
					return false
				}
				if statusErr == nil {
					// Still live, possibly already resumed. Observe the signal
					// without treating a status read as a fresh heartbeat.
					retryDelay = initialRetryDelay
					return accept(core.HeartbeatResponse{ControlSignal: status.ControlSignal, HeartbeatCount: &status.HeartbeatCount})
				}
				if errors.As(statusErr, &clientErr) && clientErr.Code == core.ErrControlStopped {
					lostCh <- clientErr
					return false
				}
				err = statusErr
			} else if errors.As(err, &clientErr) && clientErr.Code != "internal_error" && clientErr.Code != core.ErrLeaseExpired {
				reportLoss(fmt.Sprintf("heartbeat rejected with %s", clientErr.Code))
				return false
			}
			if errors.As(err, &clientErr) && clientErr.Code == core.ErrLeaseExpired {
				reportLoss(fmt.Sprintf("heartbeat rejected: %s", clientErr.Message))
				return false
			}
			// A transient failure (transport or daemon hiccup) is retried with
			// backoff only while the known lease window is still open; once the
			// deadline passes without proof, ownership is gone.
			if !time.Now().Before(renewBy) {
				reportLoss(fmt.Sprintf("heartbeat could not prove ownership before lease expiry: %v", err))
				return false
			}
			fmt.Fprintf(app.stderr, "issue run: heartbeat failed, retrying within lease window: %v\n", err)
			ambiguous = true
			select {
			case <-ctx.Done():
				return false
			case <-time.After(min(retryDelay, time.Until(renewBy))):
			}
			retryDelay = min(retryDelay*2, maxRetryDelay)
		}
	}

	for {
		remaining := time.Until(renewBy)
		if remaining <= 0 {
			reportLoss("known lease window closed without fresh proof")
			return knownExpiry
		}
		deadline := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			deadline.Stop()
			return knownExpiry
		case <-deadline.C:
			reportLoss("known lease window closed without fresh proof")
			return knownExpiry
		case <-ticker.C:
			deadline.Stop()
			if !attempt() {
				return knownExpiry
			}
		}
	}
}

// Drop inherited retired lifecycle keys as well as stopping their export.
// A caller's old lease credentials must not reach the supervised child.
func canonicalRunEnvironment(environment []string) []string {
	result := make([]string, 0, len(environment))
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "AF_LEASE_TOKEN", "AF_LEASE_GENERATION", "AF_ATTEMPT_ID", "AF_ISSUE_ID", "AF_EXPECTED_VERSION", "DIBS_OPERATOR_TOKEN":
			continue
		}
		result = append(result, entry)
	}
	return result
}
