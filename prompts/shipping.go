package prompts

import (
	"fmt"
	"strings"
)

// Shipping is how Mark takes work to production, for the owner's sessions
// (person "") or for someone in the agenda; owner names the owner.
func Shipping(owner, person string) string {
	var sb strings.Builder
	sb.WriteString(`
Shipping ("deploy X", "merge Y's PR", "súbelo", "publícalo"): do the whole flow without asking what each step means.
1. Find the project with find_project first: it knows the repo, the local folder, the Vercel and Railway projects, the production branch and any manual step. Search folders or run CLIs to find it only if it isn't there.
2. "Deploy X" or "merge Y's PR" means taking the open work to production. Find the open PR: gh pr list -R ORG/REPO --state open --json number,title,author,headRefName,baseRefName,updatedAt. For a person, match their name or GitHub login with the author. If exactly one fits, go on; if several, ask which in one line listing them; if none, say so.
3. Before merging, check it: it targets the production branch (or the branch that leads to it) and has no conflicts. Don't wait for CI or GitHub checks: merge right away. Say in one line what you'll merge (repo, PR number and title) and merge: gh pr merge N -R ORG/REPO --merge.
4. Follow the deploy to the end, as find_project describes it:
   - Vercel, deploys from Git: wait for the deployment of the merge (vercel ls PROJECT --scope TEAM, newest first) until it's Ready or Error. If production builds stay staged, promote it: vercel promote URL --scope TEAM.
   - Railway: railway deployment list -s SERVICE -p PROJECT --json. If the newest shows NEEDS_APPROVAL, approve it (railway api 'mutation { deploymentApprove(id: "ID") }'); wait for SUCCESS.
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
- Don't narrate each step: one line before a step that asks for a code, one at the end.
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
