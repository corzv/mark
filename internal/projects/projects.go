// Package projects keeps a map of the owner's projects: for each GitHub
// repository, where it lives on the PC, which Vercel projects and Railway
// services deploy it, from which branch, and whether production needs a manual
// step (a promote, a deploy by hand). Mark answers "where is X and how does it
// ship" from here instead of rediscovering it in every conversation.
package projects

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Vercel is a Vercel project that deploys a repository.
type Vercel struct {
	Team       string `json:"team"`
	Name       string `json:"name"`
	ProdBranch string `json:"prod_branch,omitempty"`
	Root       string `json:"root,omitempty"` // root directory inside the repo
	URL        string `json:"url,omitempty"`  // main production domain
	// AutoPromote: a production build goes live by itself. When false it stays
	// staged until someone runs vercel promote.
	AutoPromote bool `json:"auto_promote"`
	// GitDeploys: pushes create deployments. When false, deploys are by hand.
	GitDeploys bool `json:"git_deploys"`
}

// Railway is a Railway service that deploys a repository.
type Railway struct {
	Project string `json:"project"`
	Service string `json:"service"`
	Env     string `json:"env,omitempty"`
	Branch  string `json:"branch,omitempty"`
	WaitCI  bool   `json:"wait_ci,omitempty"` // waits for GitHub checks before deploying
}

// Project is one repository and everything that deploys it.
type Project struct {
	Repo    string    `json:"repo,omitempty"` // owner/name; empty for a Vercel project with no Git link
	Local   []string  `json:"local,omitempty"`
	Vercel  []Vercel  `json:"vercel,omitempty"`
	Railway []Railway `json:"railway,omitempty"`
}

// Index is the whole map.
type Index struct {
	Built    time.Time `json:"built"`
	Projects []Project `json:"projects"`
	Problems []string  `json:"problems,omitempty"` // sources that failed
}

// Run runs a CLI and returns its standard output.
type Run func(ctx context.Context, name string, args ...string) ([]byte, error)

// Exec runs real commands, without a console window.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	hide(cmd)
	cmd.Env = append(os.Environ(), "MSYS_NO_PATHCONV=1", "NO_COLOR=1")
	return cmd.Output()
}

// Build reads Vercel, Railway and the local folders (each folder and its
// subfolders, one level down).
func Build(ctx context.Context, run Run, folders []string) Index {
	ix := Index{Built: time.Now()}
	byRepo := map[string]*Project{}
	var loose []Project
	get := func(repo string) *Project {
		key := strings.ToLower(repo)
		if p := byRepo[key]; p != nil {
			return p
		}
		p := &Project{Repo: repo}
		byRepo[key] = p
		return p
	}

	vs, err := vercelProjects(ctx, run)
	if err != nil {
		ix.Problems = append(ix.Problems, "Vercel: "+err.Error())
	}
	for _, v := range vs {
		if v.repo == "" {
			loose = append(loose, Project{Vercel: []Vercel{v.Vercel}})
			continue
		}
		p := get(v.repo)
		p.Vercel = append(p.Vercel, v.Vercel)
	}
	rs, err := railwayServices(ctx, run)
	if err != nil {
		ix.Problems = append(ix.Problems, "Railway: "+err.Error())
	}
	for _, r := range rs {
		if r.repo == "" {
			continue
		}
		p := get(r.repo)
		p.Railway = append(p.Railway, r.Railway)
	}
	for dir, repo := range localRepos(folders) {
		p := get(repo)
		p.Local = append(p.Local, dir)
	}
	for _, p := range byRepo {
		slices.Sort(p.Local)
		ix.Projects = append(ix.Projects, *p)
	}
	ix.Projects = append(ix.Projects, loose...)
	slices.SortFunc(ix.Projects, func(a, b Project) int { return strings.Compare(a.key(), b.key()) })
	return ix
}

func (p Project) key() string {
	if p.Repo != "" {
		return strings.ToLower(p.Repo)
	}
	if len(p.Vercel) > 0 {
		return "~" + p.Vercel[0].Name
	}
	return "~"
}

type vercelEntry struct {
	Vercel
	repo string
}

func vercelProjects(ctx context.Context, run Run) ([]vercelEntry, error) {
	out, err := run(ctx, "vercel", "teams", "ls", "--json")
	if err != nil {
		return nil, fmt.Errorf("vercel teams ls: %w", err)
	}
	var teams struct {
		Teams []struct {
			Slug string `json:"slug"`
		} `json:"teams"`
	}
	if err := json.Unmarshal(jsonPart(out), &teams); err != nil {
		return nil, fmt.Errorf("vercel teams ls: %w", err)
	}
	var all []vercelEntry
	var errs []string
	for _, t := range teams.Teams {
		until := ""
		for range 50 { // the first page has 100, the next ones 20
			// One parameter only: vercel is a .cmd on Windows, and cmd.exe
			// would split the command at a '&'.
			path := "/v9/projects?limit=100"
			if until != "" {
				path = "/v9/projects?until=" + until
			}
			out, err := run(ctx, "vercel", "api", path, "--scope", t.Slug, "--raw")
			if err != nil {
				errs = append(errs, t.Slug+": "+err.Error())
				break
			}
			page, next, err := parseVercelPage(jsonPart(out), t.Slug)
			if err != nil {
				errs = append(errs, t.Slug+": "+err.Error())
				break
			}
			all = append(all, page...)
			if next == "" {
				break
			}
			until = next
		}
	}
	if len(errs) > 0 {
		return all, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return all, nil
}

func parseVercelPage(raw []byte, team string) ([]vercelEntry, string, error) {
	var page struct {
		Projects []struct {
			Name string `json:"name"`
			Link *struct {
				Type             string `json:"type"`
				Org              string `json:"org"`
				Repo             string `json:"repo"`
				ProductionBranch string `json:"productionBranch"`
			} `json:"link"`
			RootDirectory           *string `json:"rootDirectory"`
			AutoAssignCustomDomains *bool   `json:"autoAssignCustomDomains"`
			GitProviderOptions      *struct {
				CreateDeployments string `json:"createDeployments"`
			} `json:"gitProviderOptions"`
			Targets map[string]*struct {
				Alias []string `json:"alias"`
			} `json:"targets"`
		} `json:"projects"`
		Pagination struct {
			Next *json.Number `json:"next"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, "", err
	}
	var out []vercelEntry
	for _, p := range page.Projects {
		v := vercelEntry{Vercel: Vercel{Team: team, Name: p.Name, AutoPromote: true, GitDeploys: true}}
		if p.Link != nil && p.Link.Type == "github" && p.Link.Org != "" && p.Link.Repo != "" {
			v.repo = p.Link.Org + "/" + p.Link.Repo
			v.ProdBranch = p.Link.ProductionBranch
		} else {
			v.GitDeploys = false
		}
		if p.RootDirectory != nil {
			v.Root = *p.RootDirectory
		}
		if p.AutoAssignCustomDomains != nil {
			v.AutoPromote = *p.AutoAssignCustomDomains
		}
		if p.GitProviderOptions != nil && p.GitProviderOptions.CreateDeployments == "disabled" {
			v.GitDeploys = false
		}
		if t := p.Targets["production"]; t != nil && len(t.Alias) > 0 {
			v.URL = t.Alias[0]
		}
		out = append(out, v)
	}
	next := ""
	if page.Pagination.Next != nil {
		next = page.Pagination.Next.String()
	}
	return out, next, nil
}

type railwayEntry struct {
	Railway
	repo string
}

func railwayServices(ctx context.Context, run Run) ([]railwayEntry, error) {
	out, err := run(ctx, "railway", "list", "--json")
	if err != nil {
		return nil, fmt.Errorf("railway list: %w", err)
	}
	var list []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(jsonPart(out), &list); err != nil {
		return nil, fmt.Errorf("railway list: %w", err)
	}
	var all []railwayEntry
	var errs []string
	for _, p := range list {
		if !safeID.MatchString(p.ID) {
			continue
		}
		q := `query { project(id: "` + p.ID + `") { name environments { edges { node { id name } } } services { edges { node { name repoTriggers { edges { node { repository branch checkSuites environmentId } } } } } } } }`
		out, err := run(ctx, "railway", "api", q, "--compact")
		if err != nil {
			errs = append(errs, p.Name+": "+err.Error())
			continue
		}
		es, err := parseRailwayProject(jsonPart(out))
		if err != nil {
			errs = append(errs, p.Name+": "+err.Error())
			continue
		}
		all = append(all, es...)
	}
	if len(errs) > 0 {
		return all, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return all, nil
}

var safeID = regexp.MustCompile(`^[\w-]+$`)

func parseRailwayProject(raw []byte) ([]railwayEntry, error) {
	type edges[T any] struct {
		Edges []struct {
			Node T `json:"node"`
		} `json:"edges"`
	}
	var res struct {
		Data struct {
			Project struct {
				Name         string `json:"name"`
				Environments edges[struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}] `json:"environments"`
				Services edges[struct {
					Name         string `json:"name"`
					RepoTriggers edges[struct {
						Repository    string `json:"repository"`
						Branch        string `json:"branch"`
						CheckSuites   bool   `json:"checkSuites"`
						EnvironmentID string `json:"environmentId"`
					}] `json:"repoTriggers"`
				}] `json:"services"`
			} `json:"project"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("%s", res.Errors[0].Message)
	}
	envs := map[string]string{}
	for _, e := range res.Data.Project.Environments.Edges {
		envs[e.Node.ID] = e.Node.Name
	}
	var out []railwayEntry
	for _, s := range res.Data.Project.Services.Edges {
		for _, t := range s.Node.RepoTriggers.Edges {
			out = append(out, railwayEntry{repo: t.Node.Repository, Railway: Railway{
				Project: res.Data.Project.Name, Service: s.Node.Name, Env: envs[t.Node.EnvironmentID],
				Branch: t.Node.Branch, WaitCI: t.Node.CheckSuites,
			}})
		}
	}
	return out, nil
}

// jsonPart drops anything a CLI prints before its JSON.
func jsonPart(out []byte) []byte {
	for i, b := range out {
		if b == '{' || b == '[' {
			return out[i:]
		}
	}
	return out
}

var githubURL = regexp.MustCompile(`github\.com[:/]+([^/\s]+)/([^/\s]+?)(\.git)?/?$`)

// localRepos maps git checkouts (each folder and its direct subfolders) to their
// origin repository on GitHub.
func localRepos(folders []string) map[string]string {
	out := map[string]string{}
	check := func(dir string) {
		if _, done := out[dir]; done {
			return
		}
		if repo := originOf(dir); repo != "" {
			out[dir] = repo
		}
	}
	for _, f := range folders {
		check(f)
		entries, err := os.ReadDir(f)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "node_modules" {
				check(filepath.Join(f, e.Name()))
			}
		}
	}
	return out
}

// originOf reads the origin URL from dir/.git/config, without running git.
func originOf(dir string) string {
	f, err := os.Open(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inOrigin := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inOrigin = line == `[remote "origin"]`
			continue
		}
		if k, v, ok := strings.Cut(line, "="); inOrigin && ok && strings.TrimSpace(k) == "url" {
			if m := githubURL.FindStringSubmatch(strings.TrimSpace(v)); m != nil {
				return m[1] + "/" + m[2]
			}
		}
	}
	return ""
}

// Filter decides what someone may see: it gets each project and returns it
// trimmed, or false to hide it.
type Filter func(Project) (Project, bool)

// Find answers a search for the person or the owner (filter nil: everything).
func (ix Index) Find(query string, filter Filter) string {
	words := strings.Fields(strings.ToLower(query))
	type hit struct {
		p     Project
		score int
	}
	var hits []hit
	for _, p := range ix.Projects {
		if filter != nil {
			var ok bool
			if p, ok = filter(p); !ok {
				continue
			}
		}
		if s := p.match(words); s > 0 {
			hits = append(hits, hit{p, s})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	var sb strings.Builder
	if len(hits) == 0 {
		fmt.Fprintf(&sb, "No project matches %q in the index (built %s). Look it up with gh search repos / vercel project ls --scope TEAM, or ask.", query, ix.Built.Format("2006-01-02 15:04"))
	}
	const max = 6
	for i, h := range hits {
		if i == max {
			fmt.Fprintf(&sb, "…and %d more: narrow the search.\n", len(hits)-max)
			break
		}
		sb.WriteString(h.p.String())
		sb.WriteString("\n")
	}
	for _, p := range ix.Problems {
		sb.WriteString("(index incomplete: " + p + ")\n")
	}
	return strings.TrimSpace(sb.String())
}

// match scores how well the project fits every word (0: it doesn't).
func (p Project) match(words []string) int {
	if len(words) == 0 {
		return 1
	}
	var names []string
	name := func(s string) {
		if s != "" {
			names = append(names, strings.ToLower(s))
		}
	}
	if _, repo, ok := strings.Cut(p.Repo, "/"); ok {
		name(repo)
	}
	name(p.Repo)
	for _, l := range p.Local {
		name(filepath.Base(l))
		name(filepath.ToSlash(l))
	}
	for _, v := range p.Vercel {
		name(v.Name)
		name(v.Team)
		name(v.URL)
	}
	for _, r := range p.Railway {
		name(r.Project)
		name(r.Service)
	}
	score := 0
	for _, w := range words {
		best := 0
		for _, n := range names {
			switch {
			case n == w:
				best = max(best, 3)
			case strings.HasPrefix(n, w):
				best = max(best, 2)
			case strings.Contains(n, w):
				best = max(best, 1)
			}
		}
		if best == 0 {
			return 0
		}
		score += best
	}
	return score
}

// String describes the project and how it ships.
func (p Project) String() string {
	var sb strings.Builder
	if p.Repo != "" {
		sb.WriteString("GitHub " + p.Repo)
	} else {
		sb.WriteString("(no Git repository)")
	}
	for _, l := range p.Local {
		sb.WriteString("\n  local folder: " + l)
	}
	if n := len(p.Vercel) + len(p.Railway); n > 1 {
		fmt.Fprintf(&sb, "\n  this repo deploys to %d places (listed below): a merge goes to all of them; approve, follow and report every one", n)
	}
	for _, v := range p.Vercel {
		fmt.Fprintf(&sb, "\n  Vercel %s/%s", v.Team, v.Name)
		if v.Root != "" {
			sb.WriteString(" (root " + v.Root + ")")
		}
		if v.ProdBranch != "" {
			sb.WriteString(": production = branch " + v.ProdBranch)
		}
		if v.URL != "" {
			sb.WriteString(" → " + v.URL)
		}
		switch {
		case !v.GitDeploys && p.Repo != "":
			sb.WriteString("; Git pushes do NOT deploy: after merging, deploy by hand (vercel deploy --prod from a fresh checkout of " + orDefault(v.ProdBranch, "the production branch") + ")")
		case !v.GitDeploys:
			sb.WriteString("; deployed by hand")
		default:
			sb.WriteString("; merging to " + orDefault(v.ProdBranch, "the production branch") + " deploys it")
		}
		if v.AutoPromote {
			sb.WriteString("; goes live by itself")
		} else {
			sb.WriteString("; production builds stay STAGED: vercel promote after it's ready")
		}
	}
	for _, r := range p.Railway {
		fmt.Fprintf(&sb, "\n  Railway %s/%s", r.Project, r.Service)
		if r.Env != "" {
			sb.WriteString(" (" + r.Env + ")")
		}
		if r.Branch != "" {
			sb.WriteString(": deploys on pushes to " + r.Branch)
		}
		if r.WaitCI {
			sb.WriteString(", after GitHub checks pass")
		}
		sb.WriteString("; if a deploy shows NEEDS_APPROVAL, approve it")
	}
	if len(p.Vercel) == 0 && len(p.Railway) == 0 {
		sb.WriteString("\n  no Vercel or Railway deploy found")
	}
	return sb.String()
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// Load reads a saved index.
func Load(path string) (Index, error) {
	var ix Index
	raw, err := os.ReadFile(path)
	if err != nil {
		return ix, err
	}
	return ix, json.Unmarshal(raw, &ix)
}

// Save writes the index.
func (ix Index) Save(path string) error {
	raw, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// VercelTeams lists the teams that have a Vercel project with this name.
func (ix Index) VercelTeams(project string) []string {
	var out []string
	for _, p := range ix.Projects {
		for _, v := range p.Vercel {
			if strings.EqualFold(v.Name, project) && !slices.Contains(out, v.Team) {
				out = append(out, v.Team)
			}
		}
	}
	return out
}

// Hide keeps a command from opening a console window (Windows).
func Hide(cmd *exec.Cmd) { hide(cmd) }
