package server

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func (d *Daemon) sessionAgent(ctx context.Context, sessionID string) (*models.AgentIdentity, *identity.Store) {
	if d.gdb == nil || sessionID == "" {
		return nil, nil
	}
	store := identity.New(d.gdb)
	var member models.ChannelMemberSession
	if d.gdb.WithContext(ctx).Where("member_session = ?", sessionID).Limit(1).Find(&member).Error == nil && member.ChannelSession != "" {
		if d.appMgr == nil {
			return nil, nil
		}
		_, chanApp, err := d.sessionOwnerApp(member.ChannelSession)
		if err != nil {
			return nil, nil
		}
		def, err := d.appMgr.GetManifest(ctx, chanApp)
		if err != nil || def == nil || def.Channel == nil {
			return nil, nil
		}
		m := channelMemberDef(def, member.Handle)
		if m == nil {
			return nil, nil
		}
		return memberIdentity(ctx, store, member.Principal, m), store
	}
	var rows []models.SessionIdentity
	if err := d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, nil
	}
	owner, _, err := d.sessionOwnerApp(sessionID)
	if err != nil || owner != rows[0].UserID {
		return nil, nil
	}
	id, err := store.Get(ctx, rows[0].UserID, rows[0].IdentityID)
	if err != nil || id.ArchivedAt != nil {
		return nil, nil
	}
	return id, store
}

func (d *Daemon) visitorShopAgent(ctx context.Context, sessionID string) (*models.AgentIdentity, *identity.Store, string) {
	if d.gdb == nil || sessionID == "" {
		return nil, nil, ""
	}
	visitor, app, err := d.sessionOwnerApp(sessionID)
	if err != nil {
		return nil, nil, ""
	}
	e, ok := embedUserByID(visitor)
	if !ok || e.Owner == "" || !e.allows(app) {
		return nil, nil, ""
	}
	id, store := d.ownerAppIdentity(ctx, e.Owner, app)
	return id, store, e.Owner
}

func (d *Daemon) ownerAppIdentity(ctx context.Context, owner, app string) (*models.AgentIdentity, *identity.Store) {
	store := identity.New(d.gdb)
	if ids, err := store.List(ctx, owner, false); err == nil {
		for i := range ids {
			if ids[i].AppID == app && ids[i].ArchivedAt == nil {
				return &ids[i], store
			}
		}
	}
	return nil, nil
}

func (d *Daemon) shopCustomerSessionOwner(ctx context.Context, sessionID string) (string, string) {
	if d.gdb == nil || !d.gdb.Migrator().HasTable(&models.Customer{}) {
		return "", ""
	}
	owner, app, err := d.sessionOwnerApp(sessionID)
	if err != nil || owner == "" {
		return "", ""
	}
	var n int64
	d.gdb.WithContext(ctx).Model(&models.Customer{}).Where("user_id = ? AND session_id = ?", owner, sessionID).Count(&n)
	if n == 0 {
		return "", ""
	}
	return owner, app
}

func (d *Daemon) ownerCompanyVars(ctx context.Context, owner string) map[string]any {
	company := map[string]any{}
	raw, err := identity.New(d.gdb).CompanyAnswers(ctx, owner, identity.UserScope(owner))
	if err != nil {
		return company
	}
	for k, a := range decodeSheet(raw) {
		company[k] = a.display()
	}
	return company
}

type cachedVars struct {
	scope   string
	gen     uint64
	at      time.Time
	company map[string]any
	agent   map[string]any
}

const identityVarsTTL = time.Minute

var identityVarsStores atomic.Uint64

func (d *Daemon) identityVarsForSession(sessionID string) (map[string]any, map[string]any) {
	now := time.Now()
	if v, ok := d.identityVars.Load(sessionID); ok {
		c := v.(*cachedVars)
		if c.gen == identity.Generation(c.scope) && now.Sub(c.at) < identityVarsTTL {
			return c.company, c.agent
		}
	}
	company, agent, scope := d.loadIdentityVars(sessionID)
	d.identityVars.Store(sessionID, &cachedVars{scope: scope, gen: identity.Generation(scope), at: now, company: company, agent: agent})
	if identityVarsStores.Add(1)%512 == 0 {
		d.identityVars.Range(func(k, v any) bool {
			if now.Sub(v.(*cachedVars).at) >= identityVarsTTL {
				d.identityVars.Delete(k)
			}
			return true
		})
	}
	return company, agent
}

// customerAgentVars marks a customer conversation; on_web only when the customer is on the business's own page, where a
// product shows as its card from its link. On WhatsApp, Telegram or Messenger a link shows nothing: photos go instead.
func customerAgentVars(audience string, onWeb bool) map[string]any {
	out := map[string]any{"audience": audience}
	if onWeb {
		out["on_web"] = true
	}
	return out
}

// customerOnWeb says whether the customer of this conversation last wrote from the business's web page.
func (d *Daemon) customerOnWeb(ctx context.Context, sessionID string) bool {
	if d.gdb == nil || isMessagingSession(sessionID) || !d.gdb.Migrator().HasTable(&models.Customer{}) {
		return false
	}
	var c models.Customer
	if d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Order("last_contact_at desc").Limit(1).Find(&c).Error != nil || c.ID == "" {
		// A visitor not yet recorded as a customer is on the page.
		return true
	}
	return c.LastChannel == "" || c.LastChannel == channelWeb
}

func (d *Daemon) loadIdentityVars(sessionID string) (map[string]any, map[string]any, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	id, store := d.sessionAgent(ctx, sessionID)
	audience := ""
	if id == nil {
		var owner string
		if o, app := d.shopCustomerSessionOwner(ctx, sessionID); o != "" {
			owner = o
			id, store = d.ownerAppIdentity(ctx, o, app)
		} else {
			id, store, owner = d.visitorShopAgent(ctx, sessionID)
		}
		audience = "customer"
		if id == nil && owner != "" {
			company := d.ownerCompanyVars(ctx, owner)
			d.addCompanyFacts(ctx, owner, company)
			return company, customerAgentVars(audience, d.customerOnWeb(ctx, sessionID)), identity.UserScope(owner)
		}
	}
	if id == nil {
		return nil, nil, ""
	}
	company := map[string]any{}
	var companySheet map[string]sheetAnswer
	if raw, err := store.CompanyAnswersOfIdentity(ctx, id); err == nil {
		companySheet = decodeSheet(raw)
		for k, a := range companySheet {
			company[k] = a.display()
		}
	}
	agent := map[string]any{
		"name": id.Name, "handle": id.Handle, "title": id.Title, "bio": id.Bio,
		"mission": id.Mission, "brief": id.Brief,
	}
	if audience != "" {
		for k, v := range customerAgentVars(audience, d.customerOnWeb(ctx, sessionID)) {
			agent[k] = v
		}
	}
	agentSheet := decodeSheet(id.JobAnswers)
	for k, a := range agentSheet {
		if _, taken := agent[k]; !taken {
			agent[k] = a.display()
		}
	}
	if d.appMgr != nil {
		if def, err := d.appMgr.GetManifest(ctx, id.AppID); err == nil && def != nil && def.App.Identity != nil {
			for _, q := range def.App.Identity.JobSheet {
				target, sheet := agent, agentSheet
				if q.Shared {
					target, sheet = company, companySheet
				}
				if q.Type == "image" || q.Type == "file" {
					if path, ok := sheet[q.ID].Value.(string); ok && strings.TrimSpace(path) != "" {
						target[q.ID] = strings.TrimSpace(path)
					}
				}
				if v, ok := target[q.ID]; ok && strings.TrimSpace(fmt.Sprint(v)) != "" {
					continue
				}
				if text := questionDefault(q); text != "" {
					target[q.ID] = text
				}
			}
		}
	}
	if owner, ok := strings.CutPrefix(id.OwnerScope, "user:"); ok {
		d.addCompanyFacts(ctx, owner, company)
	}
	return company, agent, id.OwnerScope
}

func questionDefault(q schema.JobQuestion) string {
	label := func(v any) string {
		s := strings.TrimSpace(fmt.Sprint(v))
		for _, o := range q.Options {
			if o.Value == s && o.Label != "" {
				return o.Label
			}
		}
		return s
	}
	switch v := q.Default.(type) {
	case nil:
		return ""
	case []any:
		parts := make([]string, 0, len(v))
		for _, e := range v {
			if s := label(e); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	case bool:
		if v {
			return "yes"
		}
		return "no"
	}
	return label(q.Default)
}

func (d *Daemon) isVoiceCallSession(sessionID string) bool {
	if d.gdb == nil || sessionID == "" {
		return false
	}
	var n int64
	d.gdb.Model(&models.VoiceCall{}).Where("session_id = ?", sessionID).Count(&n)
	return n > 0
}
