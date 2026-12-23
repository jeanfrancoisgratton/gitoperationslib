package gitlab

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/unsupported"
)

// CI groups CI variables and secrets; workflow runs, artifacts and runners
// (pipelines and jobs) are not written yet.
//
// A repository scope is the project's variables of environment scope "*", an
// environment scope those of that environment scope, and an organisation
// scope a group's variables. An environment must exist (one more request),
// unless its name holds a wildcard ("review/*"), which GitLab matches against
// environments to come.
//
// Secrets are GitLab's masked and hidden variables (GitLab 17.4 or later),
// whose values can no longer be read; Variables are the others. GitLab masks
// only values of at least 8 characters, on one line, from a limited alphabet:
// it refuses the others as secrets.
type ci struct{ c *Client }

// CI implements gitoperationslib.Client.
func (c *Client) CI() gitoperationslib.CI { return ci{c} }

func (r ci) Secrets() gitoperationslib.Secrets     { return secrets{ciVars{r.c, true}} }
func (r ci) Variables() gitoperationslib.Variables { return variables{ciVars{r.c, false}} }
func (r ci) Runs() gitoperationslib.WorkflowRuns {
	return unsupported.WorkflowRuns{Backend: b, Reason: notYet}
}
func (r ci) Artifacts() gitoperationslib.WorkflowArtifacts {
	return unsupported.WorkflowArtifacts{Backend: b, Reason: notYet}
}
func (r ci) Runners() gitoperationslib.Runners {
	return unsupported.Runners{Backend: b, Reason: notYet}
}

// ciVars serves Secrets (hidden variables) and Variables (the others).
type ciVars struct {
	c      *Client
	secret bool
}

type ciVar struct {
	Key              string `json:"key"`
	Value            string `json:"value"`
	Hidden           bool   `json:"hidden"`
	Masked           bool   `json:"masked"`
	EnvironmentScope string `json:"environment_scope"`
}

// envFilter selects a variable by environment scope, in a GET's or a DELETE's
// query.
type envFilter struct {
	Scope string `url:"filter[environment_scope],omitempty"`
}

func varsPath(scope gitoperationslib.CIScope) (string, string, error) {
	switch {
	case scope.Owner == "":
		return "", "", notSupported("ci.variables", "GitLab users have no CI variables of their own")
	case scope.Repo == "":
		if scope.Environment != "" {
			return "", "", notSupported("ci.variables", "an environment belongs to a repository")
		}
		return "groups/" + url.PathEscape(scope.Owner) + "/variables", "*", nil
	}
	env := scope.Environment
	if env == "" {
		env = "*"
	}
	return "projects/" + url.PathEscape(pid(scope.Owner, scope.Repo)) + "/variables", env, nil
}

// checkEnvironment makes sure a scope's environment exists, unless it is a
// wildcard.
func (c *Client) checkEnvironment(ctx context.Context, scope gitoperationslib.CIScope) error {
	if scope.Environment == "" || strings.Contains(scope.Environment, "*") {
		return nil
	}
	envs, _, err := c.gl.Environments.ListEnvironments(pid(scope.Owner, scope.Repo), &gl.ListEnvironmentsOptions{Name: gl.Ptr(scope.Environment)}, ctxOpt(ctx))
	if err != nil {
		return convertError(err)
	}
	for _, e := range envs {
		if e.Name == scope.Environment {
			return nil
		}
	}
	return notFound("environment " + scope.Environment)
}

func (r ciVars) all(ctx context.Context, scope gitoperationslib.CIScope) ([]ciVar, error) {
	path, env, err := varsPath(scope)
	if err != nil {
		return nil, err
	}
	if err := r.c.checkEnvironment(ctx, scope); err != nil {
		return nil, err
	}
	vars, err := all(func(o gl.ListOptions) ([]ciVar, *gl.Response, error) {
		var page []ciVar
		resp, err := r.c.call(ctx, http.MethodGet, path, &o, &page)
		return page, resp, err
	})
	if err != nil {
		return nil, err
	}
	var out []ciVar
	for _, v := range vars {
		if v.Hidden == r.secret && (v.EnvironmentScope == env || v.EnvironmentScope == "") {
			out = append(out, v)
		}
	}
	return out, nil
}

// get returns a variable of the scope, secret or not.
func (r ciVars) get(ctx context.Context, scope gitoperationslib.CIScope, name string) (*ciVar, error) {
	path, env, err := varsPath(scope)
	if err != nil {
		return nil, err
	}
	var v ciVar
	q := &envFilter{}
	if scope.Repo != "" {
		q.Scope = env
	}
	if _, err := r.c.call(ctx, http.MethodGet, path+"/"+url.PathEscape(name), q, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func (r ciVars) Set(ctx context.Context, scope gitoperationslib.CIScope, name, value string) error {
	path, env, err := varsPath(scope)
	if err != nil {
		return err
	}
	if err := r.c.checkEnvironment(ctx, scope); err != nil {
		return err
	}
	cur, err := r.get(ctx, scope, name)
	switch {
	case err == nil && cur.Hidden != r.secret:
		kind := "a variable"
		if cur.Hidden {
			kind = "a secret"
		}
		return &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusConflict, Message: name + " is " + kind + " already",
			Err: gitoperationslib.ErrNameTaken}
	case err == nil:
		body := map[string]any{"value": value}
		if scope.Repo != "" {
			body["filter"] = map[string]string{"environment_scope": env}
		}
		_, err = r.c.call(ctx, http.MethodPut, path+"/"+url.PathEscape(name), body, nil)
		return err
	case !gitoperationslib.IsNotFound(err):
		return err
	}
	body := map[string]any{"key": name, "value": value}
	if scope.Repo != "" {
		body["environment_scope"] = env
	}
	if r.secret {
		body["masked_and_hidden"] = true
	}
	_, err = r.c.call(ctx, http.MethodPost, path, body, nil)
	return err
}

func (r ciVars) Delete(ctx context.Context, scope gitoperationslib.CIScope, name string) error {
	path, env, err := varsPath(scope)
	if err != nil {
		return err
	}
	cur, err := r.get(ctx, scope, name)
	if err != nil {
		return err
	}
	if cur.Hidden != r.secret {
		return notFound(name)
	}
	q := &envFilter{}
	if scope.Repo != "" {
		q.Scope = env
	}
	_, err = r.c.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(name), q, nil)
	return err
}

type secrets struct{ ciVars }

// List lists the secrets, all at once, ignoring opts: GitLab lists secrets
// and variables together.
func (r secrets) List(ctx context.Context, scope gitoperationslib.CIScope, _ gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Secret], error) {
	vars, err := r.all(ctx, scope)
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Secret]{}, err
	}
	out := make([]gitoperationslib.Secret, len(vars))
	for i, v := range vars {
		out[i] = gitoperationslib.Secret{Name: v.Key}
	}
	return page(out, nil), nil
}

func (r secrets) GetAccess(context.Context, string, string) (*gitoperationslib.SecretAccess, error) {
	return nil, notSupported("secrets.get_access", "a group's secrets are available to all its projects")
}

func (r secrets) SetWithAccess(context.Context, string, string, string, gitoperationslib.SecretAccess) error {
	return notSupported("secrets.set_with_access", "a group's secrets are available to all its projects")
}

func (r secrets) SetRepos(context.Context, string, string, []string) error {
	return notSupported("secrets.set_repos", "a group's secrets are available to all its projects")
}

type variables struct{ ciVars }

// List lists the variables, all at once, ignoring opts, as secrets.
func (r variables) List(ctx context.Context, scope gitoperationslib.CIScope, _ gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Variable], error) {
	vars, err := r.all(ctx, scope)
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Variable]{}, err
	}
	out := make([]gitoperationslib.Variable, len(vars))
	for i, v := range vars {
		out[i] = gitoperationslib.Variable{Name: v.Key, Value: v.Value}
	}
	return page(out, nil), nil
}

// Get returns a variable; a secret of that name is a 404.
func (r variables) Get(ctx context.Context, scope gitoperationslib.CIScope, name string) (*gitoperationslib.Variable, error) {
	v, err := r.get(ctx, scope, name)
	if err != nil {
		return nil, err
	}
	if v.Hidden {
		return nil, notFound("variable " + name)
	}
	return &gitoperationslib.Variable{Name: v.Key, Value: v.Value}, nil
}
