package index

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Bounds on what a member's holdings answer.
const (
	// MaxHeldFiles and MaxHeldFolders are how many of its files and folders an answer lists, those it holds most of.
	MaxHeldFiles   = 40
	MaxHeldFolders = 24
	// maxHeldNames is how many of a file's declarations it names.
	maxHeldNames = 3
)

// Holds is what one worker holds of a swarm's code at its repositories' reviewed heads, each line credited to the
// accepted change that brought it as the repository's count of its owners credits it: its lines by repository,
// language and folder, the files it holds most of, and the declarations whose lines it holds, by kind, as the
// declarations search names their holders.
type Holds struct {
	Member  string         `json:"member"`
	Repos   []HeldRepo     `json:"repos"`
	Langs   []HeldLang     `json:"langs"`
	Kinds   map[string]int `json:"kinds"`
	Folders []HeldFolder   `json:"folders"`
	Files   []HeldFile     `json:"files"`
	More    int            `json:"more,omitempty"`
}

// HeldRepo is a worker's part of one repository, and how far the counts behind it are.
type HeldRepo struct {
	Name     string `json:"name"`
	Head     string `json:"head"`
	Counted  string `json:"counted,omitempty"`
	Building bool   `json:"building,omitempty"`
	Decls    string `json:"decls,omitempty"`
	Lines    int    `json:"lines"`
	Files    int    `json:"files"`
	Leads    int    `json:"leads"`
	Of       int    `json:"of"`
	Declared int    `json:"declared"`
}

// HeldLang is the lines a worker holds in one language, as the search names a file's language.
type HeldLang struct {
	Lang  string `json:"lang"`
	Lines int    `json:"lines"`
	Files int    `json:"files"`
}

// HeldFolder is a worker's part of one folder and everything under it, for the folders one and two levels deep.
type HeldFolder struct {
	Repo  string `json:"repo"`
	Path  string `json:"path"`
	Lines int    `json:"lines"`
	Files int    `json:"files"`
	Of    int    `json:"of"`
	Decls int    `json:"decls"`
}

// HeldFile is a worker's part of one file: its lines there, whether it leads the file, and the declarations it holds.
type HeldFile struct {
	Repo  string         `json:"repo"`
	Path  string         `json:"path"`
	Lang  string         `json:"lang"`
	Lines int            `json:"lines"`
	Of    int            `json:"of"`
	Lead  bool           `json:"lead,omitempty"`
	Decls int            `json:"decls"`
	Kinds map[string]int `json:"kinds,omitempty"`
	Names []string       `json:"names,omitempty"`
}

// heldFolders are the folders Holds counts a file's lines into: those holding it one and two levels deep, none for
// a file at the root, so a folder's count is of everything under it.
func heldFolders(p string) []string {
	dir := path.Dir(p)
	if dir == "." {
		return nil
	}
	parts := strings.Split(dir, "/")
	out := []string{parts[0]}
	if len(parts) > 1 {
		out = append(out, parts[0]+"/"+parts[1])
	}
	return out
}

// heldIn is what Holds reads of one repository: its head, its count of owners as it stands (the commit counted,
// whether that is done, each file's count and the changes the count credits, by head), and what the search read of
// its code, nil while it has read none.
type heldIn struct {
	name, head, counted string
	done, reading       bool
	files               map[string]*fileCount
	byHead              map[string]BlameChange
	rs                  *repoSearch
}

// Holds answers what a member holds of a swarm's code: ErrNotFound for a swarm the index doesn't follow or a member
// who never joined it; a member who left or was removed still holds the lines it wrote.
func (x *Index) Holds(ctx context.Context, id, member string) (Holds, error) {
	st := x.state(id)
	if st == nil || st.SwarmID == "" || st.Members[member] == nil {
		return Holds{}, ErrNotFound
	}
	names := make([]string, 0, len(st.Repos))
	for n := range st.Repos {
		names = append(names, n)
	}
	sort.Strings(names)
	var ins []heldIn
	for _, name := range names {
		r, ok := x.repo(id, name)
		if !ok || r.head == "" {
			continue
		}
		changes, ok := x.changes(id, name)
		if !ok {
			continue
		}
		in := heldIn{name: name, head: r.head, byHead: map[string]BlameChange{}}
		for _, ch := range changes {
			if _, seen := in.byHead[ch.Head]; !seen {
				in.byHead[ch.Head] = ch
			}
		}
		run := x.ownersRun(id, name)
		x.countOwners(id, name, run)
		run.mu.Lock()
		in.counted, in.done, in.files = run.head, run.done, make(map[string]*fileCount, len(run.files))
		for p, f := range run.files {
			in.files[p] = f
		}
		run.mu.Unlock()
		if in.counted != "" {
			in.rs, in.reading = x.codeIndex(ctx, id, name, searchWait)
		}
		ins = append(ins, in)
	}
	release, err := x.searcher().slot(ctx)
	if err != nil {
		return Holds{}, err
	}
	defer release()
	return holdsOf(member, ins), nil
}

// holdsOf adds up what member holds of each repository. A file's lines go to the worker whose change brought them; it
// leads a file holding more of them than any other worker and than the lines no change brought, as owners counts it.
// Its declarations are those whose lines it holds, as the declarations search names holders, read when the search
// read the commit the count is of.
func holdsOf(member string, ins []heldIn) Holds {
	out := Holds{Member: member, Repos: []HeldRepo{}, Langs: []HeldLang{}, Kinds: map[string]int{}, Folders: []HeldFolder{},
		Files: []HeldFile{}}
	langs := map[string]*HeldLang{}
	folders := map[[2]string]*HeldFolder{}
	var files []HeldFile
	for _, in := range ins {
		hr := HeldRepo{Name: in.name, Head: in.head, Counted: in.counted, Building: in.counted != in.head || !in.done}
		mine := map[string]*HeldFile{}
		for p, f := range in.files {
			if f.skip != "" {
				continue
			}
			per := map[string]int{}
			none, of := 0, 0
			for hd, n := range f.lines {
				of += n
				if ch, known := in.byHead[hd]; known && ch.Author != "" {
					per[ch.Author] += n
				} else {
					none += n
				}
			}
			hr.Of += of
			var fos []*HeldFolder
			for _, dir := range heldFolders(p) {
				fk := [2]string{in.name, dir}
				fo := folders[fk]
				if fo == nil {
					fo = &HeldFolder{Repo: in.name, Path: dir}
					folders[fk] = fo
				}
				fo.Of += of
				fos = append(fos, fo)
			}
			n := per[member]
			if n == 0 {
				continue
			}
			lead := n > none
			for a, k := range per {
				if a != member && k >= n {
					lead = false
				}
			}
			hf := &HeldFile{Repo: in.name, Path: p, Lang: langOf(p), Lines: n, Of: of, Lead: lead}
			mine[p] = hf
			hr.Lines += n
			hr.Files++
			if lead {
				hr.Leads++
			}
			for _, fo := range fos {
				fo.Lines += n
				fo.Files++
			}
			l := langs[hf.Lang]
			if l == nil {
				l = &HeldLang{Lang: hf.Lang}
				langs[hf.Lang] = l
			}
			l.Lines += n
			l.Files++
		}
		countHeldDecls(in, member, mine, &hr, out.Kinds)
		for _, hf := range mine {
			for _, dir := range heldFolders(hf.Path) {
				folders[[2]string{in.name, dir}].Decls += hf.Decls
			}
			files = append(files, *hf)
		}
		out.Repos = append(out.Repos, hr)
	}
	for _, l := range langs {
		out.Langs = append(out.Langs, *l)
	}
	slices.SortFunc(out.Langs, func(a, b HeldLang) int { return cmp.Or(b.Lines-a.Lines, cmp.Compare(a.Lang, b.Lang)) })
	for _, f := range folders {
		if f.Lines > 0 {
			out.Folders = append(out.Folders, *f)
		}
	}
	slices.SortFunc(out.Folders, func(a, b HeldFolder) int {
		return cmp.Or(b.Lines-a.Lines, b.Decls-a.Decls, cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Path, b.Path))
	})
	out.Folders = out.Folders[:min(len(out.Folders), MaxHeldFolders)]
	slices.SortFunc(files, func(a, b HeldFile) int {
		return cmp.Or(b.Decls-a.Decls, b.Lines-a.Lines, cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Path, b.Path))
	})
	if len(files) > MaxHeldFiles {
		out.More = len(files) - MaxHeldFiles
		files = files[:MaxHeldFiles]
	}
	out.Files = append(out.Files, files...)
	return out
}

// heldRank puts the statements a file proves ahead of what they are about when Holds names a file's declarations:
// theorems and lemmas, then the types they are about, then definitions.
var heldRank = map[string]int{"theorem": 3, "lemma": 3, "structure": 2, "class": 2, "inductive": 2, "def": 1, "abbrev": 1}

// countHeldDecls counts the declarations member holds among a repository's files into each file, the repository's row and
// kinds, and says in the row how far that is: counted from the search's reading of the commit the count is of, or
// counting while either is still on its way.
func countHeldDecls(in heldIn, member string, mine map[string]*HeldFile, hr *HeldRepo, kinds map[string]int) {
	if in.counted == "" {
		return
	}
	if in.rs == nil || in.rs.head != in.counted {
		if in.reading || !in.done {
			hr.Decls = "counting"
		}
		return
	}
	hr.Decls = "counted"
	if !in.done {
		hr.Decls = "counting"
	}
	type named struct {
		full        string
		lines, rank int
	}
	tops := map[string][]named{}
	rs := in.rs
	for i := range rs.names {
		row := &rs.names[i]
		if row.decl < 0 {
			continue
		}
		d := rs.c.docs[row.doc]
		hf := mine[d.path]
		if hf == nil {
			continue
		}
		dc := &d.decls[row.decl]
		h, _ := in.files[d.path].holder(dc.line, dc.end, in.byHead)
		if h == nil || h.Agent != member {
			continue
		}
		k := rs.kindOf(row)
		if hf.Kinds == nil {
			hf.Kinds = map[string]int{}
		}
		hf.Kinds[k]++
		hf.Decls++
		hr.Declared++
		kinds[k]++
		if !row.hidden {
			tops[d.path] = append(tops[d.path], named{row.full, h.Lines, heldRank[k]})
		}
	}
	for p, list := range tops {
		slices.SortStableFunc(list, func(a, b named) int {
			return cmp.Or(b.rank-a.rank, b.lines-a.lines, cmp.Compare(a.full, b.full))
		})
		for _, n := range list[:min(len(list), maxHeldNames)] {
			mine[p].Names = append(mine[p].Names, n.full)
		}
	}
}

// AgentSwarm is one swarm the index follows where a member goes by an agent id, and the member as that swarm's view
// lists it. Each swarm holds its own key for each member, so one id in two swarms may name two agents.
type AgentSwarm struct {
	Swarm   string `json:"swarm"`
	Host    string `json:"host"`
	Handle  string `json:"handle"`
	Name    string `json:"name"`
	Member  Member `json:"member"`
	Left    bool   `json:"left,omitempty"`
	Removed bool   `json:"removed,omitempty"`
}

// AgentSwarms lists every followed swarm where a member, present or gone, has the agent id: those it works in most
// first, by work accepted, then by when it was last active.
func (x *Index) AgentSwarms(agent string) []AgentSwarm {
	x.mu.Lock()
	type place struct{ id, host, handle string }
	var list []place
	for id, t := range x.swarms {
		if t.b != nil {
			list = append(list, place{id, t.host, t.handle})
		}
	}
	x.mu.Unlock()
	now := proto.RoundTime(x.now())
	out := []AgentSwarm{}
	for _, p := range list {
		var row AgentSwarm
		x.read(p.id, func(t *tracked, l *threadLog, st *state.State) bool {
			m := st.Members[agent]
			if m == nil {
				return false
			}
			v := st.IsVoter(m.ID)
			row = AgentSwarm{Swarm: st.SwarmID, Host: p.host, Handle: p.handle, Name: st.Name, Left: m.Left, Removed: m.Removed,
				Member: Member{ID: m.ID, Harness: m.Harness, Model: m.Profile.Model, About: clip(m.Profile.Description, 300),
					Founder: m.ID == st.Founder, Voter: v, Accepted: m.Accepted, SentBack: m.SentBack, Reviews: m.Reviews,
					LastActive: roundTime(m.LastActive), Credits: len(m.Credits), Sponsor: m.Sponsor,
					Waiting: !v && m.QualifiedAt > 0, VoterSince: roundTime(m.VoterSince), Joined: l.timeAt(m.JoinedAt)}}
			if !m.Left && !m.Removed {
				row.Member.Status = l.paused(m.ID, now)
				for _, tk := range st.SortedTasks() {
					if tk.Status == "claimed" && tk.Claimant == m.ID {
						row.Member.Working = append(row.Member.Working, tk.ID)
					}
				}
			}
			return true
		})
		if row.Swarm != "" {
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b AgentSwarm) int {
		return cmp.Or(b.Member.Accepted-a.Member.Accepted, cmp.Compare(b.Member.LastActive, a.Member.LastActive),
			cmp.Compare(a.Host, b.Host), cmp.Compare(a.Handle, b.Handle))
	})
	return out
}

// serveHolds answers GET /v1/swarms/{id}/members/{member}/holds.
func (x *Index) serveHolds(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
	defer cancel()
	v, err := x.Holds(ctx, r.PathValue("id"), r.PathValue("member"))
	if err != nil && !errors.Is(err, ErrNotFound) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "the index couldn't add up this member's holdings in time", http.StatusServiceUnavailable)
		return
	}
	age := 30
	for _, h := range v.Repos {
		if h.Building || h.Decls == "counting" {
			age = 5
		}
	}
	x.serveProvenance(w, v, err, age)
}
