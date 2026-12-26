// Command gh emulates only the issue and comment endpoints used by publish.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

type comment struct {
	ID      int    `json:"id"`
	Body    string `json:"body"`
	URL     string `json:"html_url"`
	Created string `json:"created_at"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	valid := regexp.MustCompile(`^repos/[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+/issues/[1-9][0-9]*(/comments)?$`)
	if len(args) < 2 || args[0] != "api" || !valid.MatchString(args[1]) || strings.Contains(args[1], "/../") {
		return fmt.Errorf("unexpected gh arguments: %q", args)
	}
	endpoint := strings.TrimSuffix(args[1], "/comments")
	url := "https://github.com/" + strings.TrimPrefix(endpoint, "repos/")
	out := json.NewEncoder(os.Stdout)
	if endpoint == args[1] && len(args) == 2 {
		return out.Encode(map[string]string{
			"title": "Offline issue", "state": "open", "html_url": url,
			"comments_url": "https://api.github.com/" + endpoint + "/comments",
		})
	}
	list := slices.Equal(args[2:], []string{"--paginate", "--slurp"})
	post := slices.Equal(args[2:], []string{"--method", "POST", "--input", "-"})
	if endpoint == args[1] || (!list && !post) {
		return fmt.Errorf("unexpected gh arguments: %q", args)
	}

	// Serialize individual requests, not the list/post pair. Concurrent
	// publishers can both observe a missing marker and post in one second.
	dir := filepath.Join(os.Getenv("HOME"), "gh", endpoint)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "comments.jsonl"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	comments := []comment{}
	dec := json.NewDecoder(f)
	for {
		var c comment
		err = dec.Decode(&c)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		comments = append(comments, c)
	}
	if list {
		return out.Encode([][]comment{comments})
	}
	var input struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		return err
	}
	if input.Body == "" {
		return fmt.Errorf("empty body")
	}
	id := len(comments) + 1
	c := comment{ID: id, Body: input.Body, URL: fmt.Sprintf("%s#issuecomment-%d", url, id), Created: "2026-07-03T19:35:00Z"}
	if err := json.NewEncoder(f).Encode(c); err != nil {
		return err
	}
	return out.Encode(c)
}
