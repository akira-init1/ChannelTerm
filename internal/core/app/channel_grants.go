package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// ReviewedTerminalOperation applies a signed change to an explicitly reviewed
// subset of registration-scoped terminal grants. Older Hosts reject the operation.
const ReviewedTerminalOperation = "terminal.reviewed"

// ErrGrantReviewChanged indicates that the reviewed grant or Agent changed before publication.
var ErrGrantReviewChanged = errors.New("reviewed terminal permissions or Agent changed; refresh and review")

// BusinessGrantRequest addresses one Agent's business operations on a saved
// Channel, live Session or dedicated file profile. Grants pin reviewed targets
// and registration-scoped requests carry their generation.
type BusinessGrantRequest struct {
	Action        string               `json:"action"`
	ChannelID     string               `json:"channel_id,omitempty"`
	SessionID     string               `json:"session_id,omitempty"`
	SSHProfile    string               `json:"ssh_profile,omitempty"`
	ProfileTarget *ProfileGrantTarget  `json:"profile_target,omitempty"`
	AgentID       string               `json:"agent_id"`
	Generation    string               `json:"credential_generation,omitempty"`
	ExecutorID    string               `json:"executor_id,omitempty"`
	Lifetime      string               `json:"lifetime,omitempty"`
	Operation     string               `json:"operation,omitempty"`
	Registration  string               `json:"registration_generation,omitempty"`
	Target        *config.SavedChannel `json:"target,omitempty"`
	Root          string               `json:"root,omitempty"`
	// ReviewedAgentRevision binds the displayed identity and admission to its issuance.
	ReviewedAgentRevision string `json:"reviewed_agent_revision,omitempty"`
	// ReviewedTerminal binds each participating operation to its configured old value.
	ReviewedTerminal map[string]bool `json:"reviewed_terminal,omitempty"`
}

// BusinessGrantView distinguishes the configured records from operations
// available on this registration. Cleanup of an admitted device task remains
// observable through its own status until it has actually finished.
type BusinessGrantView struct {
	Channel            config.SavedChannel   `json:"channel,omitzero"`
	SessionID          string                `json:"session_id,omitempty"`
	SessionEndpoint    string                `json:"session_endpoint,omitempty"`
	SSHProfile         string                `json:"ssh_profile,omitempty"`
	ProfileTarget      *ProfileGrantTarget   `json:"profile_target,omitempty"`
	AgentID            string                `json:"agent_id"`
	Generation         string                `json:"credential_generation"`
	ExecutorID         string                `json:"executor_id"`
	Registration       string                `json:"registration_generation"`
	Root               string                `json:"root"`
	PersistentRoot     string                `json:"persistent_root"`
	PersistentExecutor string                `json:"persistent_executor,omitempty"`
	LoginMode          string                `json:"login_mode"`
	Login              *config.SSHLoginGrant `json:"login,omitempty"`
	Supported          []string              `json:"supported"`
	Temporary          []string              `json:"temporary"`
	Persistent         []string              `json:"persistent"`
	Effective          []string              `json:"effective"`
	BlockedBy          string                `json:"blocked_by,omitempty"`
	StoppingTransfers  []string              `json:"stopping_transfers"`
	FencedTerminal     []string              `json:"fenced_terminal,omitempty"`
}

func channelOperations(backend string) []string {
	ops := []string{"terminal.read", "terminal.write", "terminal.exec"}
	if backend == "serial" {
		return append(ops, "terminal.uboot", "terminal.rsp", "file.serial.receive", "file.serial.send")
	}
	return append(ops, "file.scp.receive", "file.scp.send", "file.sftp.receive", "file.sftp.send")
}

func terminalRuleOperation(r *config.TerminalAccessRule, operation string) *map[string]string {
	switch operation {
	case "terminal.read":
		return &r.Read
	case "terminal.write":
		return &r.Write
	case "terminal.exec":
		return &r.Exec
	case "terminal.uboot":
		return &r.UBoot
	case "terminal.rsp":
		return &r.RSP
	}
	return nil
}

func sshBusinessOperation(g *config.SSHBusinessGrant, operation string) *bool {
	switch operation {
	case "terminal.read":
		return &g.Read
	case "terminal.write":
		return &g.Write
	case "terminal.exec":
		return &g.Exec
	case "file.sftp.send":
		return &g.SFTPSend
	case "file.sftp.receive":
		return &g.SFTPReceive
	case "file.scp.send":
		return &g.SCPSend
	case "file.scp.receive":
		return &g.SCPReceive
	}
	return nil
}

// Only validated operation names reach this conversion. Protocol and direction
// stay paired through grant selection, cancellation and task admission.
func (q BusinessGrantRequest) filePermission(operation string) config.FilePermission {
	protocol, direction, _ := strings.Cut(strings.TrimPrefix(operation, "file."), ".")
	return config.FilePermission{ClientID: q.AgentID, CredentialGeneration: q.Generation, Protocol: protocol, Direction: direction}
}

func (q BusinessGrantRequest) validateEdit(view BusinessGrantView) error {
	if q.ExecutorID != "" && q.ExecutorID != view.ExecutorID {
		return errors.New("requested executor does not own this management endpoint")
	}
	if q.Operation == ReviewedTerminalOperation {
		if len(q.ReviewedTerminal) == 0 || q.Lifetime != "temporary" || q.Registration == "" || q.SSHProfile != "" ||
			(q.Action != "grant" && q.Action != "revoke") || q.ProfileTarget != nil || q.Root != "" {
			return errors.New("reviewed terminal permissions require temporary grants on a live registration")
		}
		if q.ChannelID != "" && (q.Target == nil || *q.Target != view.Channel) {
			return errors.New("reviewed Channel target changed")
		}
		for op := range q.ReviewedTerminal {
			if !strings.HasPrefix(op, "terminal.") || !slices.Contains(view.Supported, op) {
				return errors.New("unsupported reviewed terminal permission")
			}
		}
	} else if q.ReviewedTerminal != nil || q.ReviewedAgentRevision != "" {
		return errors.New("unexpected reviewed terminal permissions")
	}
	if q.Action == "inspect" {
		if q.Operation != "" || q.Lifetime != "" || q.Target != nil || q.ProfileTarget != nil || q.Root != "" || (q.Registration != "" && q.SessionID == "") {
			return errors.New("inspect accepts only a grant subject")
		}
		return nil
	}
	if q.Generation != view.Generation || q.ExecutorID != view.ExecutorID {
		return errors.New("executor or credential issuance changed")
	}
	if q.Lifetime != "temporary" && q.Lifetime != "persistent" && !(q.Action == "revoke" && q.Lifetime == "all") {
		return errors.New("invalid grant lifetime")
	}
	if q.Lifetime == "persistent" && (view.Channel.Backend != "ssh" || view.ExecutorID == "") {
		return errors.New("persistent grants require a designated SSH executor")
	}
	if q.Operation != ReviewedTerminalOperation && !slices.Contains(view.Supported, q.Operation) && !(q.Action == "revoke" && q.Operation == "all") {
		return errors.New("unsupported Channel operation")
	}
	switch q.Action {
	case "revoke":
		if (q.Target != nil && q.Operation != ReviewedTerminalOperation) || q.ProfileTarget != nil || q.Root != "" {
			return errors.New("revocation accepts no new target or root")
		}
	case "grant":
		if q.ChannelID != "" && (q.Target == nil || *q.Target != view.Channel) {
			return errors.New("grant requires the reviewed Channel target")
		}
		if strings.HasPrefix(q.Operation, "file.") {
			if q.Root == "" || q.Root != view.Root {
				return errors.New("grant requires the current Host file root")
			}
		} else if q.Root != "" {
			return errors.New("terminal grant cannot specify a file root")
		}
	default:
		return errors.New("unknown grant action")
	}
	if q.Action == "grant" && q.Lifetime == "temporary" && q.SSHProfile == "" && q.Registration == "" {
		return errors.New("temporary grant requires the verified registration")
	}
	if q.Registration != "" && ((q.Lifetime != "temporary" && q.SessionID == "") || q.Registration != view.Registration) {
		return ErrChannelNotOwned
	}
	return nil
}

func (q BusinessGrantRequest) editPersistent(view BusinessGrantView, old *config.SSHBusinessGrant) (*config.SSHBusinessGrant, error) {
	g := config.SSHBusinessGrant{Endpoint: view.Channel.Endpoint, Port: view.Channel.SSHPort, HostKey: view.Channel.SSHHostKey}
	if old != nil {
		g = *old
		if q.Action == "grant" && !g.Matches(view.Channel) {
			return nil, errors.New("revoke the previous target before granting its replacement")
		}
	}
	for _, op := range channelOperations("ssh") {
		if op != q.Operation && q.Operation != "all" {
			continue
		}
		*sshBusinessOperation(&g, op) = q.Action == "grant"
	}
	if q.Action == "grant" && strings.HasPrefix(q.Operation, "file.") {
		if g.Root != "" && g.Root != q.Root {
			return nil, errors.New("revoke the previous file scope before granting a new root")
		}
		g.Root = q.Root
	}
	if !g.SCPSend && !g.SCPReceive && !g.SFTPSend && !g.SFTPReceive {
		g.Root = ""
		if !g.Read && !g.Write && !g.Exec {
			return nil, nil
		}
	}
	return &g, nil
}

func (q BusinessGrantRequest) editTemporary(ops []string, rule config.TerminalAccessRule, file fileGrant) (config.TerminalAccessRule, fileGrant, error) {
	// Both callers hold the publication lock. Validate every old bit before
	// cloning or publishing any part of this Agent's new policy.
	for op, expected := range q.ReviewedTerminal {
		dst := terminalRuleOperation(&rule, op)
		if dst == nil || ((*dst)[q.AgentID] == q.Generation) != expected {
			return rule, file, ErrGrantReviewChanged
		}
	}
	next := maps.Clone(file)
	for _, op := range ops {
		if q.Operation == ReviewedTerminalOperation {
			old, reviewed := q.ReviewedTerminal[op]
			if !reviewed || old == (q.Action == "grant") {
				continue
			}
		} else if q.Operation != "all" && op != q.Operation {
			continue
		}
		if dst := terminalRuleOperation(&rule, op); dst != nil {
			m := maps.Clone(*dst)
			if q.Action == "grant" {
				if m == nil {
					m = make(map[string]string)
				}
				m[q.AgentID] = q.Generation
			} else if m[q.AgentID] == q.Generation {
				delete(m, q.AgentID)
			}
			*dst = m
		} else {
			if q.Action == "grant" {
				if next == nil {
					next = make(fileGrant)
				}
				next[q.filePermission(op)] = true
			} else {
				delete(next, q.filePermission(op))
			}
		}
	}
	return rule, next, rule.ValidateGrants()
}

// ManageBusinessGrants is the common administrator boundary for inspecting,
// granting and revoking business access. A record is identified by the subject,
// resource, lifetime and operation. A revoke with lifetime or operation "all"
// selects every matching record on this execution Host.
func (a *Application) ManageBusinessGrants(ctx context.Context, q BusinessGrantRequest) (BusinessGrantView, error) {
	var view BusinessGrantView
	if err := CheckHostManagement(ctx); err != nil {
		return view, err
	}
	if !config.ValidClientID(q.AgentID) {
		return view, errors.New("invalid Agent ID")
	}
	switch {
	case q.ChannelID != "":
		if !config.ValidChannelID(q.ChannelID) || q.SessionID != "" || q.SSHProfile != "" || q.ProfileTarget != nil {
			return view, errors.New("invalid Channel grant subject")
		}
	case q.SessionID != "":
		if len(q.SessionID) > 512 || q.SSHProfile != "" || q.Target != nil || q.ProfileTarget != nil {
			return view, errors.New("invalid Session grant subject")
		}
	default:
		if q.SSHProfile == "" || len(q.SSHProfile) > 512 || q.Target != nil {
			return view, errors.New("invalid file profile grant subject")
		}
	}
	ctx, done, err := a.beginHostWork(ctx, "")
	if err != nil {
		return view, err
	}
	defer done()
	l := &a.logins
	if l.clients.Path == "" || q.ChannelID != "" && a.catalog.Path == "" {
		return view, errors.New("Host has no authorization registry")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Imports read ordinary files before taking the admission locks. Serialize
	// with their whole read/publish transaction so a late import cannot undo
	// an acknowledged full revocation.
	a.transfers.reload.Lock()
	defer a.transfers.reload.Unlock()
	a.access.terminalReload.Lock()
	defer a.access.terminalReload.Unlock()
	snapshot, err := l.clients.AgentGrantAuthority(ctx, q.AgentID, q.Generation)
	if err != nil {
		return view, err
	}
	if q.Operation == ReviewedTerminalOperation && q.ReviewedAgentRevision != snapshot.Revision {
		return view, ErrGrantReviewChanged
	}
	view.AgentID, view.Generation, view.ExecutorID = q.AgentID, snapshot.Generation, l.executor
	if q.ChannelID == "" {
		view, err = a.manageTemporaryResource(ctx, q, view, snapshot.WriteAllowed)
	} else {
		view, err = a.manageSavedGrants(ctx, q, view, snapshot)
	}
	if err == nil {
		a.masterValve.mu.Lock()
		if a.masterValve.window == nil {
			view.Effective = []string{}
			view.BlockedBy = "master_valve_closed"
		} else if q.ChannelID != "" {
			a.access.mu.Lock()
			if a.access.channelValves[q.ChannelID].closed {
				view.Effective = []string{}
				view.BlockedBy = "channel_valve_closed"
			}
			a.access.mu.Unlock()
		}
		a.masterValve.mu.Unlock()
	}
	return view, err
}

// Management holds the login publication and import locks. Durable edits never
// wait for device work; a late connection activates only the resulting policy.
func (a *Application) manageSavedGrants(ctx context.Context, q BusinessGrantRequest, view BusinessGrantView, snapshot config.AgentGrantSnapshot) (BusinessGrantView, error) {
	l := &a.logins
	authority := snapshot.Delegations
	var err error
	view.Channel, err = a.reviewedGrantChannel(q, authority)
	if err != nil {
		return view, err
	}
	view.Supported = channelOperations(view.Channel.Backend)
	view.LoginMode = "manual"
	if value, ok := authority.Grants[q.ChannelID]; ok && l.executor != "" {
		view.LoginMode, view.Login = "persistent", &value
	}
	if current := l.current[loginSubject{q.ChannelID, q.AgentID}]; current != nil && current.mode == "on-demand" && current.generation == view.Generation && current.epoch == authority.Epoch {
		view.LoginMode, view.Login = "on-demand", &current.grant
	}
	policy := authority.Business[q.ChannelID]
	if policy.AgentID != q.AgentID {
		policy.Grant = nil
	}
	if policy.Grant != nil {
		view.PersistentExecutor = policy.ExecutorID
		if policy.ExecutorID != l.executor && q.Action != "inspect" && q.Lifetime != "temporary" {
			return view, ErrChannelNotOwned
		}
	}
	c := &a.transfers
	c.mu.Lock()
	a.access.mu.Lock()
	b := a.access.bindings[q.ChannelID]
	if gen, id := a.manager.RegistrationIdentity(b.sessionID, b.reference); id == q.ChannelID && gen == b.generation {
		view.Registration = gen
	}
	if c.fileServiceEnabledLocked() {
		view.Root = c.settings.Root
	}
	a.access.mu.Unlock()
	c.mu.Unlock()
	if err := q.validateEdit(view); err != nil {
		return view, err
	}
	if q.Action == "inspect" {
		q.Generation = view.Generation
	}
	updatePersistent := q.Action != "inspect" && q.Lifetime != "temporary" && view.Channel.Backend == "ssh" && l.executor != ""
	var storeErr error
	if updatePersistent {
		next, err := q.editPersistent(view, policy.Grant)
		if err != nil {
			return view, err
		}
		policy = config.SSHBusinessPolicy{ExecutorID: l.executor, ChannelID: q.ChannelID, AgentID: q.AgentID, Generation: q.Generation, Grant: next}
		storeErr = l.clients.SetBusinessOperation(ctx, policy, q.Operation)
		// A directory sync failure may follow replacement. Fence live protected rights.
		if storeErr != nil {
			policy.Grant = nil
		}
		view.PersistentExecutor = ""
		if policy.Grant != nil {
			view.PersistentExecutor = policy.ExecutorID
		}
	}
	c.mu.Lock()
	a.access.mu.Lock()
	b = a.access.bindings[q.ChannelID]
	gen, id := a.manager.RegistrationIdentity(b.sessionID, b.reference)
	view.Registration = ""
	if id == q.ChannelID && gen == b.generation {
		view.Registration = gen
	}
	before := a.access.terminalPolicies[b.reference]
	liveErr := a.applySavedGrantLocked(q, &view, b, policy, storeErr == nil)
	view.FencedTerminal = before.revokedOperations(q.AgentID, q.Generation)
	rule := a.access.terminalPolicies[b.reference].rule
	file := c.manualLive[b.reference]
	view.Temporary, view.Persistent, view.StoppingTransfers = []string{}, []string{}, []string{}
	for _, op := range view.Supported {
		if policy.Grant != nil {
			view.PersistentRoot = policy.Grant.Root
			if enabled := sshBusinessOperation(policy.Grant, op); enabled != nil && *enabled {
				view.Persistent = append(view.Persistent, op)
			}
		}
		if m := terminalRuleOperation(&rule, op); m != nil {
			if (*m)[q.AgentID] == q.Generation {
				view.Temporary = append(view.Temporary, op)
			}
		} else if file[q.filePermission(op)] {
			view.Temporary = append(view.Temporary, op)
		}
	}
	owner := resultOwner{clientID: q.AgentID, credential: q.Generation}
	effectiveFiles := c.live[b.reference]
	if !c.fileServiceEnabledLocked() {
		effectiveFiles = nil
	}
	view.StoppingTransfers = c.stoppingTransfersLocked(q.AgentID, q.Generation, b.reference, "")
	a.access.mu.Unlock()
	c.mu.Unlock()
	if err = errors.Join(liveErr, storeErr); err != nil {
		return view, err
	}
	view.Effective = []string{}
	if view.Registration != "" {
		subject := WithClientIdentity(context.Background(), session.ClientIdentity{Kind: "agent", ID: q.AgentID})
		subject = WithClientAccess(WithCredentialGeneration(subject, q.Generation), ClientAccess{Write: snapshot.WriteAllowed})
		if !snapshot.WriteAllowed {
			effectiveFiles = nil
		}
		info := a.channelInfo(subject, view.Channel, b.reference, effectiveFiles, owner)
		for _, op := range info.Permissions {
			if slices.Contains(view.Supported, op) {
				view.Effective = append(view.Effective, op)
			}
		}
	}
	return view, nil
}

// applySavedGrantLocked publishes a single effective union while both admission
// locks are held. A failed persistent write still fences its old live projection.
func (a *Application) applySavedGrantLocked(q BusinessGrantRequest, view *BusinessGrantView, b channelBinding, policy config.SSHBusinessPolicy, stored bool) error {
	if b.reference == "" {
		if q.Registration != "" || q.Action == "grant" && q.Lifetime == "temporary" {
			return ErrChannelNotOwned
		}
		return nil
	}
	if q.Registration != "" && q.Registration != view.Registration {
		return ErrChannelNotOwned
	}
	access := &a.access
	c := &a.transfers
	rule := access.terminalPolicies[b.reference].rule
	editTemp := stored && q.Action != "inspect" && q.Lifetime != "persistent"
	if editTemp {
		if q.Action == "grant" || q.Operation == ReviewedTerminalOperation {
			target := config.ChannelTarget{Endpoint: view.Channel.Endpoint, SSHPort: view.Channel.SSHPort, SSHHostKey: view.Channel.SSHHostKey}
			if !target.MatchesTarget(b.channel) {
				return ErrChannelNotOwned
			}
		}
		next, files, err := q.editTemporary(view.Supported, rule, c.manualLive[b.reference])
		if err != nil {
			return err
		}
		rule = next
		c.setTemporaryFileGrantLocked(b.reference, files)
	}
	changed := editTemp
	if prior, ok := access.business[b.reference][q.AgentID]; ok && prior.generation == q.Generation {
		approved := policy.Grant
		if policy.ExecutorID != a.logins.executor {
			approved = nil
		}
		changed = access.setActiveBusinessLocked(b.reference, q.AgentID, q.Generation, retainedBusiness(prior.grant, approved)) || changed
	}
	if changed {
		a.publishChannelGrantsLocked(b.reference, rule)
		execWasOn, reviewedExec := q.ReviewedTerminal["terminal.exec"]
		if q.Action == "grant" && q.Lifetime == "temporary" && (q.Operation == "terminal.exec" || reviewedExec && !execWasOn) {
			p := access.terminalPolicies[b.reference]
			if p.channelCommands == nil {
				p.channelCommands = make(map[terminalSubject]bool)
			}
			p.channelCommands[terminalSubject{q.AgentID, q.Generation}] = true
			access.terminalPolicies[b.reference] = p
		}
	}
	return nil
}

func (a *Application) reviewedGrantChannel(q BusinessGrantRequest, authority config.SSHLoginAuthority) (config.SavedChannel, error) {
	saved, err := a.catalog.ByID(q.ChannelID)
	if err != nil {
		if q.Operation == ReviewedTerminalOperation || q.Action != "revoke" && q.Action != "inspect" {
			return saved, err
		}
		// Removing a catalog definition leaves its existing Session and tasks
		// alone. An operator can still withdraw rights using its immutable ID.
		a.access.mu.Lock()
		saved = a.access.bindings[q.ChannelID].channel
		a.access.mu.Unlock()
		if saved.ID == "" {
			prior := authority.Business[q.ChannelID]
			if prior.Grant == nil || prior.ExecutorID != a.logins.executor || prior.AgentID != q.AgentID || a.logins.executor == "" {
				return saved, err
			}
			saved = config.SavedChannel{ID: q.ChannelID, Name: q.ChannelID, Backend: "ssh", Endpoint: prior.Grant.Endpoint, SSHPort: prior.Grant.Port, SSHHostKey: prior.Grant.HostKey}
		}
		err = nil
	}
	return saved, err
}
