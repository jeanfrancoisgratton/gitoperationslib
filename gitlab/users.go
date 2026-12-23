package gitlab

import (
	"context"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/unsupported"
)

// users implements the parts of Users that GitLab users need: the rest is
// administration, not written yet.
type users struct {
	unsupported.Users
	c *Client
}

// Users implements gitoperationslib.Client; only Me and Get are implemented.
func (c *Client) Users() gitoperationslib.Users {
	return users{unsupported.Users{Backend: b, Reason: notYet}, c}
}

func (u users) Me(ctx context.Context) (*gitoperationslib.CurrentUser, error) {
	me, err := u.c.currentUser(ctx)
	if err != nil {
		return nil, err
	}
	out := &gitoperationslib.CurrentUser{User: convertUser(me), TwoFactorAuth: gl.Ptr(me.TwoFactorEnabled)}
	if me.Bot {
		out.Type = "Bot"
	}
	return out, nil
}

func (u users) Get(ctx context.Context, login string) (*gitoperationslib.User, error) {
	id, err := u.c.userID(ctx, login)
	if err != nil {
		return nil, err
	}
	gu, _, err := u.c.gl.Users.GetUser(id, gl.GetUsersOptions{}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	out := convertUser(gu)
	return &out, nil
}

func convertUser(u *gl.User) gitoperationslib.User {
	out := gitoperationslib.User{
		ID: u.ID, Login: u.Username, FullName: u.Name, Email: u.Email, Description: u.Bio, Website: u.WebsiteURL,
		Location: u.Location, IsAdmin: u.IsAdmin, Active: u.State == "active", HTMLURL: u.WebURL, AvatarURL: u.AvatarURL,
		Company: u.Organization, CreatedAt: timeOf(u.CreatedAt), LastLogin: timeOf(u.LastSignInAt),
		Visibility: gitoperationslib.OwnerVisibility("public"),
	}
	if out.Email == "" {
		out.Email = u.PublicEmail
	}
	if u.PrivateProfile {
		out.Visibility = gitoperationslib.OwnerVisibility("private")
	}
	if u.Locked {
		out.ProhibitLogin = true
	}
	return out
}
