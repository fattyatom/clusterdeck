package gitops

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

const maxComposeFiles = 40

// composeNames are the files doco-cd looks for when a deployment names none.
var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// oneOrMore reads what Compose allows as a single value or as a list, where an
// entry is a path or an object that holds one.
type oneOrMore []string

func (l *oneOrMore) UnmarshalJSON(raw []byte) error {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		items = []json.RawMessage{raw}
	}
	for _, item := range items {
		var s string
		if json.Unmarshal(item, &s) == nil {
			*l = append(*l, s)
			continue
		}
		var o struct {
			Path oneOrMore `json:"path"`
		}
		if err := json.Unmarshal(item, &o); err != nil {
			return err
		}
		*l = append(*l, o.Path...)
	}
	return nil
}

type composeFile struct {
	Include  []composeInclude          `json:"include"`
	Services map[string]composeService `json:"services"`
	Configs  map[string]composeSource  `json:"configs"`
	Secrets  map[string]composeSource  `json:"secrets"`
}

type composeSource struct {
	File string `json:"file"`
}

type composeService struct {
	Image     string          `json:"image"`
	Extends   composeExtends  `json:"extends"`
	EnvFile   oneOrMore       `json:"env_file"`
	LabelFile oneOrMore       `json:"label_file"`
	Build     composeBuild    `json:"build"`
	Volumes   []composeVolume `json:"volumes"`
}

type composeInclude struct {
	paths      []string
	envFiles   []string
	projectDir string
}

func (i *composeInclude) UnmarshalJSON(raw []byte) error {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		i.paths = []string{s}
		return nil
	}
	var o struct {
		Path       oneOrMore `json:"path"`
		EnvFile    oneOrMore `json:"env_file"`
		ProjectDir string    `json:"project_directory"`
	}
	err := json.Unmarshal(raw, &o)
	i.paths, i.envFiles, i.projectDir = o.Path, o.EnvFile, o.ProjectDir
	return err
}

type composeExtends struct{ file string }

func (e *composeExtends) UnmarshalJSON(raw []byte) error {
	var service string
	if json.Unmarshal(raw, &service) == nil {
		return nil
	}
	var o composeSource
	err := json.Unmarshal(raw, &o)
	e.file = o.File
	return err
}

// composeBuild holds the folders and files an image is built from.
type composeBuild []string

func (b *composeBuild) UnmarshalJSON(raw []byte) error {
	var dir string
	if json.Unmarshal(raw, &dir) == nil {
		*b = composeBuild{dir}
		return nil
	}
	var o struct {
		Context    string          `json:"context"`
		Dockerfile string          `json:"dockerfile"`
		Additional json.RawMessage `json:"additional_contexts"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return err
	}
	*b = composeBuild{cmp.Or(o.Context, ".")}
	if o.Dockerfile != "" {
		*b = append(*b, path.Join(o.Context, o.Dockerfile))
	}
	if len(o.Additional) == 0 {
		return nil
	}
	var pairs []string
	if json.Unmarshal(o.Additional, &pairs) == nil {
		for _, p := range pairs {
			_, dir, _ := strings.Cut(p, "=")
			*b = append(*b, dir)
		}
		return nil
	}
	var named map[string]string
	err := json.Unmarshal(o.Additional, &named)
	for _, dir := range named {
		*b = append(*b, dir)
	}
	return err
}

// composeVolume is the path a volume mounts, or "" for a named volume.
type composeVolume string

func (v *composeVolume) UnmarshalJSON(raw []byte) error {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if strings.HasPrefix(s, "$") {
			*v = composeVolume(s)
		} else if src, _, _ := strings.Cut(s, ":"); strings.HasPrefix(src, ".") {
			*v = composeVolume(src)
		}
		return nil
	}
	var o struct {
		Type   string `json:"type"`
		Source string `json:"source"`
	}
	err := json.Unmarshal(raw, &o)
	if o.Type == "bind" {
		*v = composeVolume(o.Source)
	}
	return err
}

type composeResolver struct {
	g    *GitHub
	repo string
	ref  string
	set  *renderSet
	seen map[string]bool
}

// elsewhere says whether a path is not one of the repository's: on the machine,
// or fetched from another place.
func elsewhere(ref string) bool {
	return ref == "" || path.IsAbs(ref) || strings.Contains(ref, "://") || strings.HasPrefix(ref, "git@") || strings.HasPrefix(ref, "github.com/")
}

func (r *composeResolver) add(dir, ref string) (string, bool, error) {
	if elsewhere(ref) {
		return "", false, nil
	}
	if strings.Contains(ref, "$") {
		return "", false, fmt.Errorf("the path %q depends on a variable", ref)
	}
	p, ok := localRef(dir, ref)
	if !ok {
		return "", false, fmt.Errorf("the path %q covers the whole repository", ref)
	}
	// It can be a file or a folder: Compose does not say.
	r.set.files[p], r.set.dirs[p] = true, true
	return p, true, nil
}

// file follows one Compose file, whose paths are relative to dir.
func (r *composeResolver) file(ctx context.Context, p, dir string) (*composeFile, error) {
	if r.seen[dir+":"+p] {
		return nil, nil
	}
	r.seen[dir+":"+p] = true
	if len(r.seen) > maxComposeFiles {
		return nil, fmt.Errorf("more than %d Compose files", maxComposeFiles)
	}
	raw, err := r.g.file(ctx, r.repo, p, r.ref)
	if err != nil {
		return nil, err
	}
	var c composeFile
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	var files []string
	for _, sources := range []map[string]composeSource{c.Configs, c.Secrets} {
		for _, s := range sources {
			files = append(files, s.File)
		}
	}
	for _, s := range c.Services {
		files = append(append(append(files, s.EnvFile...), s.LabelFile...), s.Build...)
		for _, v := range s.Volumes {
			files = append(files, string(v))
		}
		extended, ok, err := r.add(dir, s.Extends.file)
		if err != nil {
			return nil, err
		}
		if ok {
			if _, err := r.file(ctx, extended, path.Dir(extended)); err != nil {
				return nil, err
			}
		}
	}
	for _, i := range c.Include {
		files = append(files, i.envFiles...)
		if err := r.include(ctx, dir, i); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		if _, _, err := r.add(dir, f); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

// include follows the files of one entry. Their paths are all relative to its
// project_directory, or else to the folder of the first one.
func (r *composeResolver) include(ctx context.Context, dir string, i composeInclude) error {
	project := ""
	if i.projectDir != "" {
		p, ok := localRef(dir, i.projectDir)
		if !ok || strings.Contains(p, "$") {
			return fmt.Errorf("the project_directory %q is not a folder of the repository", i.projectDir)
		}
		project = p
	}
	for _, f := range i.paths {
		p, ok, err := r.add(dir, f)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if project == "" {
			project = path.Dir(p)
		}
		if _, err := r.file(ctx, p, project); err != nil {
			return err
		}
	}
	return nil
}

// composed follows the Compose files of a stack at a commit. The images are
// those of its own files, where a later file wins.
func (g *GitHub) composed(ctx context.Context, repo, ref string, st stack, set *renderSet) (images []string, err error) {
	names := st.ComposeFiles
	if len(names) == 0 {
		list, _, err := g.contents(ctx, repo, st.dir(), ref)
		if err != nil {
			return nil, err
		}
		for _, want := range composeNames {
			if len(names) == 0 && slices.ContainsFunc(list, func(e contentEntry) bool { return e.Type == "file" && e.Name == want }) {
				names = []string{want}
			}
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("%s has no Compose file at %s", st.dir(), short(ref))
		}
	}
	r := &composeResolver{g: g, repo: repo, ref: ref, set: set, seen: map[string]bool{}}
	for _, f := range st.EnvFiles {
		if _, _, err := r.add(st.dir(), strings.TrimPrefix(f, "remote:")); err != nil {
			return nil, err
		}
	}
	byService := map[string]string{}
	for _, name := range names {
		p, ok, err := r.add(st.dir(), name)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%q is not a file of the repository", name)
		}
		c, err := r.file(ctx, p, st.dir())
		if isStatus(err, http.StatusNotFound) {
			return nil, fmt.Errorf("a Compose file of %s is missing at %s", st.Name, short(ref))
		}
		if err != nil {
			return nil, err
		}
		if c == nil {
			continue
		}
		for service, s := range c.Services {
			if s.Image != "" {
				byService[service] = s.Image
			}
		}
	}
	for _, image := range byService {
		images = append(images, image)
	}
	slices.Sort(images)
	return slices.Compact(images), nil
}
