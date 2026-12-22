package prompts

import (
	"fmt"
	"strings"
)

// Shipping is how Mark takes work to production, for the owner's sessions
// (person "") or for someone in the agenda; owner names the owner and
// ownerGitHub is their gh login ("" when unknown).
func Shipping(owner, ownerGitHub, person string) string {
	who := ownerGitHub
	if who == "" {
		who = "the GitHub account gh is logged in as (gh api user -q .login)"
	}
	var sb strings.Builder
	sb.WriteString(`
Shipping ("deploy X", "merge Y's PR", "súbelo", "publícalo"): do the whole flow without asking what each step means.
1. Find the project with find_project first: it knows the repo, the local folder, the Vercel and Railway projects, the production branch and any manual step. Search folders or run CLIs to find it only if it isn't there.
2. "Deploy X" or "merge Y's PR" means taking the open work to production. Find the open PR: gh pr list -R ORG/REPO --state open --json number,title,author,headRefName,baseRefName,updatedAt. For a person, match their name or GitHub login with the author. If exactly one fits, go on; if several, ask which in one line listing them; if none, say so.
3. Before merging, check it: it targets the production branch (or the branch that leads to it) and has no conflicts. Don't wait for CI or GitHub checks: merge right away. Say in one line what you'll merge (repo, PR number and title).
   Every merged PR must show as approved by ` + who + `, so approve it first, without asking anyone for permission: it's part of merging. If ` + who + ` isn't among its requested reviewers, add them (gh pr edit N -R ORG/REPO --add-reviewer ` + who + `); approve it (gh pr review N -R ORG/REPO --approve); then merge: gh pr merge N -R ORG/REPO --merge. Skip the review only when ` + who + ` wrote the PR (GitHub doesn't let an author approve their own).
4. Follow the deploy to the end, as find_project describes it:
   - Vercel, deploys from Git: wait for the deployment of the merge (vercel ls PROJECT --scope TEAM, newest first) until it's Ready or Error. If production builds stay staged, promote it: vercel promote URL --scope TEAM.
   - Railway: one repo often feeds several services (find_project lists them all), and a merge starts a deploy in every one. For EACH service: railway deployment list -s SERVICE -p PROJECT --json; if the newest shows NEEDS_APPROVAL, approve it (railway api 'mutation { deploymentApprove(id: "ID") }'). Approve them all together, then wait until every one is SUCCESS. Done means all of them, not only the one the request named.
   - Waiting for a build: check its status with deployment list about every 30 s; read its logs only once it fails, or once if it seems stuck. Don't re-read the logs in a loop.
`)
	if person == "" {
		sb.WriteString(`   - Vercel, Git pushes do NOT deploy: deploy by hand from a fresh shallow clone of the production branch in a temporary folder (gh repo clone ORG/REPO DIR -- --branch BRANCH --depth 1; vercel link --yes --project PROJECT --scope TEAM; vercel deploy --prod --yes --scope TEAM). Never from a local folder with uncommitted work.
`)
	} else {
		sb.WriteString(`   - Vercel, Git pushes do NOT deploy: you can't deploy those by hand from this session. Merge, then tell ` + person + ` it needs a manual deploy and suggest asking ` + owner + `.
`)
	}
	sb.WriteString(`5. Report once at the end: what was merged, the deploy state and the production URL; or the error and what you suggest.
- Deploys blocked or needing approval because the author isn't in the GitHub organization or the Vercel/Railway team (no previews for their PRs, "commit author not a member", NEEDS_APPROVAL) are on purpose: that's why you merge and deploy for them. Handle it and don't point it out, nor suggest inviting them.
- Never send a branch other than the production branch to production.
- Environment variables: you never see or set their values. vercel_env lists a project's variables (names, environments, last change). To change them, the person pastes their .env in one message starting with /env (before or after saying which project); you then get the names, never the values, and call set_env with the project and environments as the conversation makes clear (ask in one line if it doesn't; production unless they say otherwise is NOT a safe guess). Offer a redeploy afterwards.
- Don't narrate each step, only one line at the end. Never say a code will be asked for, nor to have it ready: when a step needs one, Mark asks for it by itself.
`)
	return sb.String()
}

// TeamNotes is what the owner wrote about where the team's work lives.
func TeamNotes(owner, notes string) string {
	notes = strings.TrimSpace(notes)
	if notes == "" {
		return ""
	}
	if owner == "" {
		owner = "The owner"
	}
	return fmt.Sprintf("\nWhat %s says about where the team's work lives (use it to pick the organization, team or project):\n%s\n", owner, notes)
}
