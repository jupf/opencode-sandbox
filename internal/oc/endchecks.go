package oc

// The checks after a session.
//
// A session can leave things on the host that take effect later, when the
// user works there: a git repository the session created, a rebase it left
// open, editor settings. ocbox looks for them when the session ends. They
// are one list, because a session can also end without them (the terminal
// was closed, ocbox was killed, the computer went down): the next start in
// the directory then runs those of the checks that still can tell something
// (catchUp).

// sessionEnd is what the checks know about the session that ended.
type sessionEnd struct {
	d *Docker
	// rec is the record of the session: its directory, project, subnet,
	// start, and what the start noted for the checks
	rec sessionRecord
	// find gives the git directories and files below a directory
	find func(wd string) (dirs, files []string)
	// scan is the state of the git repositories at the start. nil: git scan
	// off, or the checks run late
	scan *gitScan
}

// endCheck is one check. run says what it found and reports whether it
// warned.
type endCheck struct {
	name string
	// late: the check also runs at the next start, for a session that ended
	// without ocbox. A check that cannot is one that compares with what
	// only the running ocbox knew, or that a start does anyway; the comment
	// at the entry says which.
	late bool
	run  func(a *App, e *sessionEnd) bool
}

// endChecks in the order their messages appear.
var endChecks = []endCheck{
	// not late: `ocbox blocked` shows it at any time, catchUp points there
	{name: "blocked and denied requests", run: func(a *App, e *sessionEnd) bool {
		return a.sessionSummary(e.d, e.rec.Root, e.rec.Subnet, e.rec.Start)
	}},
	// not late: every start scans for new repositories (startGitScan)
	{name: "new git repositories", run: func(a *App, e *sessionEnd) bool {
		return e.scan.end(a, e.find)
	}},
	{name: "unfinished git operations", late: true, run: func(a *App, e *sessionEnd) bool {
		return a.warnUnfinishedGit(e.rec.Dir, sessionGitDirs(e.rec.Dir, a.S.GitScan, e.find))
	}},
	{name: "folders that lost their case-sensitivity", late: true, run: func(a *App, e *sessionEnd) bool {
		return a.warnCaseLost(e.rec.Dir, e.rec.CaseDirs)
	}},
	{name: "editor settings the session created", late: true, run: func(a *App, e *sessionEnd) bool {
		return a.warnEditorDirs(e.rec.Dir, e.rec.EditorMissing)
	}},
	// not late: every start compares the OpenCode config in the home itself
	// (planSession)
	{name: "OpenCode config in the home", run: func(a *App, e *sessionEnd) bool {
		return a.warnHomeConfig(e.rec.Root, "during this session", false)
	}},
}

// runEndChecks runs the checks, all of them or only the late ones, and
// reports whether one warned.
func (a *App) runEndChecks(e *sessionEnd, lateOnly bool) bool {
	warned := false
	for _, c := range endChecks {
		if lateOnly && !c.late {
			continue
		}
		if c.run(a, e) {
			warned = true
		}
	}
	return warned
}
