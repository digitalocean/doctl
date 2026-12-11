// Package sandbox is the DigitalOcean Sandbox SDK: a small client over the
// /v2/sandboxes API with defaults, waiting and paging, commands, exec and file
// transfer.
//
//	c, err := sandbox.NewClient(nil) // reads DIGITALOCEAN_ACCESS_TOKEN
//	if err != nil { ... }
//
//	sb, err := c.Create(ctx, nil) // coding-base, mars-2vcpu-4gb
//	if err != nil { ... }
//	defer sb.Kill(ctx)
//
//	_ = sb.Pause(ctx)
//	_ = sb.Resume(ctx)
//
//	_, err = sb.Files.Upload(ctx, "/workspace/hello.txt", strings.NewReader("hello\n"), nil)
//	var buf bytes.Buffer
//	_, err = sb.Files.Download(ctx, "/workspace/hello.txt", &buf, nil)
//
//	res, err := sb.Exec.RunShell(ctx, "cat /workspace/hello.txt", nil)
//	fmt.Print(res.Stdout, res.ExitCode, res.OK)
//
//	preview, err := sb.GetPreviewURL(ctx, 8080)
//	_ = preview.WaitUntilReady(ctx, nil)
//	fmt.Println(preview.URL())
//
// A non-zero exit is not an error unless ExecOptions.Check is set: then Run and
// RunShell return the result and a *CommandError. ExecOptions.Timeout sets the
// timeout as a time.Duration. Go keeps sb.Exec.Run because Go cannot call a
// struct field.
//
// Client.CreateAgent creates a sandbox with an agent in it (POST /v2/sandboxes
// with an agent object) and returns an AgentSandbox. An AgentSandbox is a
// Sandbox, so Exec, Files, Commands, snapshots, Pause and Resume all work on
// it, and Kill deletes the sandbox. The sandbox ID is also the agent's session
// ID. AgentSandbox.Agent is the agent (Run, Send, Events, History, approvals
// and Cancel, on the sandbox API's agent routes).
//
//	box, err := c.CreateAgent(ctx, &sandbox.AgentParams{
//		Agent: &sandbox.Agent{Harness: "claude-code", Model: "anthropic-claude-sonnet-4"},
//	})
//	if err != nil { ... }
//	defer box.Kill(ctx)
//	res, err := box.Agent.Run(ctx, "Fix the failing test", nil)
//
// Every call goes through godo's Sandboxes service, so auth, retries and
// User-Agent match the rest of godo. Use that service
// (godo.Client.Sandboxes) directly when you want the raw API.
package sandbox
