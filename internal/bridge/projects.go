package bridge

import (
	"slices"
	"strings"

	"mark/internal/grants"
	"mark/internal/mcpserver"
	"mark/internal/projects"
)

// ProjectIndex is Mark's map of projects (projects.Cache).
type ProjectIndex interface {
	Find(query string, filter projects.Filter) string
	VercelTeams(project string) []string
}

const noIndex = "Mark has no project index here. Look the project up with gh / vercel / railway."

// FindProject answers find_project for the owner: everything.
func (b *Bridge) FindProject(query string) string {
	if b.Projects == nil {
		return noIndex
	}
	return b.Projects.Find(query, nil)
}

// personFinder answers find_project for someone in the agenda, with what their
// permissions open as they are at each call.
func (b *Bridge) personFinder(id int64) mcpserver.FindFunc {
	if b.Projects == nil {
		return nil
	}
	return func(query string) string {
		p, err := b.Store.PersonByID(id)
		if err != nil || !b.canUseMark(p) {
			return "No access."
		}
		return b.Projects.Find(query, personView(b.accessOf(p), b.grantsEnv().Owner))
	}
}

// personView hides what someone can't use: the organizations and Vercel teams
// they weren't given (the owner's personal accounts included), the CLIs they
// don't have, and the folders outside theirs.
func personView(set grants.Set, owner grants.Owner) projects.Filter {
	has := func(cli string) bool { return slices.Contains(set.CLIs, cli) }
	return func(p projects.Project) (projects.Project, bool) {
		org, _, _ := strings.Cut(p.Repo, "/")
		repoOK := p.Repo != "" && owner.GitHub != "" && set.GitHub.Allows(org, strings.EqualFold(org, owner.GitHub))
		if p.Repo != "" && owner.GitHub != "" && strings.EqualFold(org, owner.GitHub) && !set.GitHub.Personal {
			return p, false // never show the owner's personal repositories unless opened
		}
		var local []string
		for _, l := range p.Local {
			if set.Inside(l, "") {
				local = append(local, l)
			}
		}
		p.Local = local
		var vs []projects.Vercel
		for _, v := range p.Vercel {
			if owner.Vercel != "" && set.Vercel.Allows(v.Team, owner.PersonalTeam(v.Team)) {
				vs = append(vs, v)
			}
		}
		p.Vercel = vs
		if !has("railway") {
			p.Railway = nil
		}
		if !repoOK && len(p.Local) == 0 && len(p.Vercel) == 0 && len(p.Railway) == 0 {
			return p, false
		}
		if !repoOK && p.Repo != "" {
			p.Repo += " (not in their GitHub permissions: read-only through the folders, if any)"
		}
		return p, true
	}
}

// personTools are the read-only tools of someone's session, answered with what
// their permissions open at each call.
func (b *Bridge) personTools(id int64) mcpserver.DelegateTools {
	return mcpserver.DelegateTools{Find: b.personFinder(id), Env: b.personEnvNames(id), SetEnv: b.personSetEnv(id)}
}
