package apptest

import "github.com/devuo/opendx/internal/slacksim"

// SlackIdentity is a Slack account as Sign in with Slack reports it.
type SlackIdentity = slacksim.Identity

// FakeSlackOIDC is the fake Slack the app signs in with: a stand-in for
// Slack's OpenID Connect provider, shared with the local simulator.
type FakeSlackOIDC = slacksim.Server

// RequiredScope is the exact scope Sign in with Slack must request.
const RequiredScope = slacksim.RequiredScope
