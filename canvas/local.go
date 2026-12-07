package canvas

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// Local 在同机进程内执行现有的画布协议。
type Local struct {
	Executable string
}

type localSession struct {
	cancel context.CancelFunc
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Scanner
}

// Open 启动一个固定的 OpenPencil 子进程。
func (p Local) Open(ctx context.Context, spec Spec) (Session, Reply, error) {
	if ValidateSkills(spec.Skills) != nil {
		return nil, Reply{}, ErrProtocol
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, p.Executable)
	cmd.Dir = filepath.Dir(spec.OutputDir)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TMPDIR=" + cmd.Dir, "GOFIG_AGENT_CANVAS_RPC=1", "PEEK_AGENT_CANVAS_RPC=1"}
	for _, name := range []string{"GOFIG_AGENT_FONT_DIR", "GOFIG_AGENT_CJK_FONT", "PEEK_AGENT_FONT_DIR", "PEEK_AGENT_CJK_FONT"} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, Reply{}, ErrUnavailable
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		cancel()
		return nil, Reply{}, ErrUnavailable
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		cancel()
		return nil, Reply{}, ErrUnavailable
	}
	scanner := bufio.NewScanner(io.LimitReader(output, 24<<20))
	scanner.Buffer(make([]byte, 4096), 8<<20)
	session := &localSession{cmd: cmd, cancel: cancel, input: input, output: scanner}

	// 画布只需要协议占位值，实际请求和模型网络配置均由调度进程持有。
	payload := map[string]any{
		"version": 1, "runId": spec.RunID, "outputDir": spec.OutputDir,
		"prompt": "Peek canvas session", "model": map[string]string{"provider": "openai-compatible", "model": "canvas"},
		"limits": map[string]int{"maxSteps": spec.MaxSteps},
	}
	if spec.InputPath != "" {
		payload["inputPath"] = spec.InputPath
	}
	if len(spec.References) != 0 {
		payload["references"] = spec.References
	}
	if len(spec.SelectionIDs) != 0 {
		payload["selectionIds"] = spec.SelectionIDs
	}
	if len(spec.Skills) != 0 {
		payload["skills"] = spec.Skills
	}
	reply, err := session.exchange(payload)
	if err != nil || reply.Error != "" {
		session.Close()
		return nil, Reply{}, ErrProtocol
	}
	return session, reply, nil
}

func (s *localSession) Do(command Command) (Reply, error) {
	return s.exchange(command)
}

func (s *localSession) exchange(input any) (Reply, error) {
	var reply Reply
	data, err := json.Marshal(input)
	if err != nil {
		return reply, err
	}
	if _, err := s.input.Write(append(data, '\n')); err != nil || !s.output.Scan() ||
		json.Unmarshal(s.output.Bytes(), &reply, json.MatchCaseInsensitiveNames(true)) != nil {
		return reply, ErrProtocol
	}
	return reply, nil
}

func (s *localSession) Close() {
	s.cancel()
	_ = s.input.Close()
	_ = s.cmd.Wait()
}
