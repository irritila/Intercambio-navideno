package main

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

type App struct {
	store   *Store
	pages   map[string]*template.Template
	baseURL string
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.home)
	mux.HandleFunc("POST /events", a.createEvent)

	mux.HandleFunc("GET /admin/{token}", a.admin(a.adminPage))
	mux.HandleFunc("POST /admin/{token}/participants", a.admin(a.addParticipant))
	mux.HandleFunc("POST /admin/{token}/participants/{id}/delete", a.admin(a.removeParticipant))
	mux.HandleFunc("POST /admin/{token}/exclusions", a.admin(a.addExclusion))
	mux.HandleFunc("POST /admin/{token}/exclusions/delete", a.admin(a.removeExclusion))
	mux.HandleFunc("POST /admin/{token}/draw", a.admin(a.draw))
	mux.HandleFunc("POST /admin/{token}/undraw", a.admin(a.undraw))

	mux.HandleFunc("GET /p/{token}", a.member(a.participantHome))
	mux.HandleFunc("GET /p/{token}/people/{pid}", a.member(a.personList))
	mux.HandleFunc("POST /p/{token}/items", a.member(a.addItem))
	mux.HandleFunc("GET /p/{token}/items/{id}/edit", a.member(a.editItemForm))
	mux.HandleFunc("POST /p/{token}/items/{id}", a.member(a.updateItem))
	mux.HandleFunc("POST /p/{token}/items/{id}/delete", a.member(a.deleteItem))
	mux.HandleFunc("POST /p/{token}/items/{id}/claim", a.member(a.claim))
	mux.HandleFunc("POST /p/{token}/items/{id}/unclaim", a.member(a.unclaim))
	return secureHeaders(mux)
}

func secureHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Los tokens viajan en el path: sin esto, al hacer clic en un link de
		// Amazon/Liverpool el token se filtraría en el header Referer.
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// ---------- helpers ----------

type flash struct{ Kind, Text string }

var flashes = map[string]flash{
	"drawn":      {"ok", "¡Sorteo realizado! Cada quien ya puede ver a quién le tocó."},
	"undrawn":    {"ok", "Sorteo cancelado. Puedes editar participantes y volver a sortear."},
	"nosolution": {"err", "No hay forma de sortear con esas exclusiones. Quita alguna."},
	"toofew":     {"err", "Se necesitan al menos 3 participantes."},
	"drawnlock":  {"err", "El sorteo ya se hizo. Cancélalo para cambiar participantes."},
	"dup":        {"err", "Ya existe alguien con ese nombre."},
	"claimed":    {"ok", "¡Listo! Lo apartaste. Nadie más lo podrá apartar."},
	"taken":      {"err", "Alguien se te adelantó y ya lo apartó."},
	"unclaimed":  {"ok", "Lo soltaste; ya está libre otra vez."},
	"added":      {"ok", "Agregado a tu lista."},
	"saved":      {"ok", "Cambios guardados."},
	"deleted":    {"ok", "Eliminado de tu lista."},
	"invalid":    {"err", "Revisa los datos: el nombre es obligatorio y el link debe ser http(s)."},
}

func (a *App) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) {
	if f, ok := flashes[r.URL.Query().Get("m")]; ok {
		data["Flash"] = f
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.pages[page].ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("render %s: %v", page, err)
	}
}

func redirect(w http.ResponseWriter, r *http.Request, path, msg string) {
	if msg != "" {
		path += "?m=" + msg
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

func (a *App) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "No encontrado", http.StatusNotFound)
		return
	}
	log.Printf("error: %v", err)
	http.Error(w, "Error interno", http.StatusInternalServerError)
}

func (a *App) absURL(r *http.Request, path string) string {
	if a.baseURL != "" {
		return a.baseURL + path
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}

func pathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id
}

func field(r *http.Request, name string, max int) (string, bool) {
	v := strings.TrimSpace(r.FormValue(name))
	return v, utf8.RuneCountInString(v) <= max
}

// normalizeURL acepta "amazon.com.mx/..." y le antepone https://; rechaza
// cualquier esquema que no sea http(s) (javascript:, data:, etc.).
func normalizeURL(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

type itemForm struct{ Title, URL, Price, Notes string }

func parseItemForm(r *http.Request) (itemForm, bool) {
	var f itemForm
	var ok1, ok2, ok3, ok4, ok5 bool
	f.Title, ok1 = field(r, "title", 200)
	rawURL, ok2 := field(r, "url", 2000)
	f.Price, ok3 = field(r, "price", 50)
	f.Notes, ok4 = field(r, "notes", 1000)
	f.URL, ok5 = normalizeURL(rawURL)
	return f, f.Title != "" && ok1 && ok2 && ok3 && ok4 && ok5
}

// ---------- público ----------

func (a *App) home(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, "home", map[string]any{})
}

func (a *App) createEvent(w http.ResponseWriter, r *http.Request) {
	name, ok1 := field(r, "name", 100)
	budget, ok2 := field(r, "budget", 50)
	date, ok3 := field(r, "date", 50)
	if name == "" || !ok1 || !ok2 || !ok3 {
		redirect(w, r, "/", "invalid")
		return
	}
	e, err := a.store.CreateEvent(r.Context(), name, budget, date)
	if err != nil {
		a.fail(w, err)
		return
	}
	redirect(w, r, "/admin/"+e.AdminToken, "")
}

// ---------- organizador ----------

type adminHandler func(http.ResponseWriter, *http.Request, Event)

func (a *App) admin(h adminHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		e, err := a.store.EventByAdminToken(r.Context(), r.PathValue("token"))
		if err != nil {
			a.fail(w, err)
			return
		}
		h(w, r, e)
	}
}

func adminPath(e Event) string { return "/admin/" + e.AdminToken }

type participantLink struct {
	Participant
	URL, WhatsApp string
}

func (a *App) adminPage(w http.ResponseWriter, r *http.Request, e Event) {
	ps, err := a.store.Participants(r.Context(), e.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	xs, err := a.store.Exclusions(r.Context(), e.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	links := make([]participantLink, len(ps))
	for i, p := range ps {
		u := a.absURL(r, "/p/"+p.Token)
		msg := fmt.Sprintf("¡Hola %s! 🎄 Este es tu link personal para el intercambio \"%s\". Ahí haces tu lista de deseos y ves a quién te tocó regalarle. No lo compartas: %s", p.Name, e.Name, u)
		links[i] = participantLink{p, u, "https://wa.me/?text=" + url.QueryEscape(msg)}
	}
	a.render(w, r, "admin", map[string]any{
		"Event": e, "Participants": links, "Exclusions": xs,
		"AdminURL": a.absURL(r, adminPath(e)), "CanDraw": len(ps) >= 3,
	})
}

func (a *App) addParticipant(w http.ResponseWriter, r *http.Request, e Event) {
	name, ok := field(r, "name", 60)
	if name == "" || !ok {
		redirect(w, r, adminPath(e), "invalid")
		return
	}
	switch err := a.store.AddParticipant(r.Context(), e.ID, name); {
	case errors.Is(err, ErrAlreadyDrawn):
		redirect(w, r, adminPath(e), "drawnlock")
	case errors.Is(err, ErrDuplicate):
		redirect(w, r, adminPath(e), "dup")
	case err != nil:
		a.fail(w, err)
	default:
		redirect(w, r, adminPath(e)+"#participantes", "")
	}
}

func (a *App) removeParticipant(w http.ResponseWriter, r *http.Request, e Event) {
	switch err := a.store.RemoveParticipant(r.Context(), e.ID, pathID(r, "id")); {
	case errors.Is(err, ErrAlreadyDrawn):
		redirect(w, r, adminPath(e), "drawnlock")
	case err != nil:
		a.fail(w, err)
	default:
		redirect(w, r, adminPath(e)+"#participantes", "")
	}
}

func (a *App) addExclusion(w http.ResponseWriter, r *http.Request, e Event) {
	x, _ := strconv.ParseInt(r.FormValue("a"), 10, 64)
	y, _ := strconv.ParseInt(r.FormValue("b"), 10, 64)
	if err := a.store.AddExclusion(r.Context(), e.ID, x, y); err != nil && !errors.Is(err, ErrDuplicate) {
		a.fail(w, err)
		return
	}
	redirect(w, r, adminPath(e)+"#exclusiones", "")
}

func (a *App) removeExclusion(w http.ResponseWriter, r *http.Request, e Event) {
	x, _ := strconv.ParseInt(r.FormValue("a"), 10, 64)
	y, _ := strconv.ParseInt(r.FormValue("b"), 10, 64)
	if err := a.store.RemoveExclusion(r.Context(), e.ID, x, y); err != nil {
		a.fail(w, err)
		return
	}
	redirect(w, r, adminPath(e)+"#exclusiones", "")
}

func (a *App) draw(w http.ResponseWriter, r *http.Request, e Event) {
	switch err := a.store.Draw(r.Context(), e.ID); {
	case errors.Is(err, ErrNoSolution):
		redirect(w, r, adminPath(e), "nosolution")
	case errors.Is(err, ErrTooFew):
		redirect(w, r, adminPath(e), "toofew")
	case errors.Is(err, ErrAlreadyDrawn):
		redirect(w, r, adminPath(e), "")
	case err != nil:
		a.fail(w, err)
	default:
		redirect(w, r, adminPath(e), "drawn")
	}
}

func (a *App) undraw(w http.ResponseWriter, r *http.Request, e Event) {
	if err := a.store.Undraw(r.Context(), e.ID); err != nil {
		a.fail(w, err)
		return
	}
	redirect(w, r, adminPath(e), "undrawn")
}

// ---------- participante ----------

type memberHandler func(http.ResponseWriter, *http.Request, Participant, Event)

func (a *App) member(h memberHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, e, err := a.store.ParticipantByToken(r.Context(), r.PathValue("token"))
		if err != nil {
			a.fail(w, err)
			return
		}
		h(w, r, p, e)
	}
}

func homePath(p Participant) string { return "/p/" + p.Token }

func (a *App) participantHome(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	ctx := r.Context()
	receiver, err := a.store.ReceiverOf(ctx, me.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	items, err := a.store.ListItems(ctx, me.ID, me.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	claims, err := a.store.MyClaims(ctx, me.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	all, err := a.store.Participants(ctx, e.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	others := all[:0]
	for _, p := range all {
		if p.ID != me.ID {
			others = append(others, p)
		}
	}
	a.render(w, r, "participant", map[string]any{
		"Event": e, "Me": me, "Receiver": receiver, "Items": items, "Claims": claims, "Others": others,
	})
}

func (a *App) personList(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	ctx := r.Context()
	owner, err := a.store.Participant(ctx, e.ID, pathID(r, "pid"))
	if err != nil {
		a.fail(w, err)
		return
	}
	if owner.ID == me.ID {
		redirect(w, r, homePath(me), "")
		return
	}
	items, err := a.store.ListItems(ctx, me.ID, owner.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	receiver, err := a.store.ReceiverOf(ctx, me.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.render(w, r, "person", map[string]any{
		"Event": e, "Me": me, "Owner": owner, "Items": items,
		"IsMyReceiver": receiver != nil && receiver.ID == owner.ID,
	})
}

func (a *App) addItem(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	f, ok := parseItemForm(r)
	if !ok {
		redirect(w, r, homePath(me), "invalid")
		return
	}
	if err := a.store.AddItem(r.Context(), me.ID, f.Title, f.URL, f.Price, f.Notes); err != nil {
		a.fail(w, err)
		return
	}
	redirect(w, r, homePath(me), "added")
}

func (a *App) editItemForm(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	it, err := a.store.OwnItem(r.Context(), me.ID, pathID(r, "id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	a.render(w, r, "edit_item", map[string]any{"Event": e, "Me": me, "Item": it})
}

func (a *App) updateItem(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	f, ok := parseItemForm(r)
	id := pathID(r, "id")
	if !ok {
		redirect(w, r, fmt.Sprintf("%s/items/%d/edit", homePath(me), id), "invalid")
		return
	}
	if err := a.store.UpdateItem(r.Context(), me.ID, id, f.Title, f.URL, f.Price, f.Notes); err != nil {
		a.fail(w, err)
		return
	}
	redirect(w, r, homePath(me), "saved")
}

func (a *App) deleteItem(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	if err := a.store.DeleteItem(r.Context(), me.ID, pathID(r, "id")); err != nil {
		a.fail(w, err)
		return
	}
	redirect(w, r, homePath(me), "deleted")
}

// back regresa a donde estaba el usuario (su home o la lista de alguien).
func back(r *http.Request, me Participant) string {
	if pid := r.FormValue("from"); pid != "" {
		if _, err := strconv.ParseInt(pid, 10, 64); err == nil {
			return homePath(me) + "/people/" + pid
		}
	}
	return homePath(me)
}

func (a *App) claim(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	switch err := a.store.Claim(r.Context(), me, pathID(r, "id")); {
	case errors.Is(err, ErrAlreadyClaimed):
		redirect(w, r, back(r, me), "taken")
	case err != nil:
		a.fail(w, err)
	default:
		redirect(w, r, back(r, me), "claimed")
	}
}

func (a *App) unclaim(w http.ResponseWriter, r *http.Request, me Participant, e Event) {
	if err := a.store.Unclaim(r.Context(), me.ID, pathID(r, "id")); err != nil && !errors.Is(err, ErrNotFound) {
		a.fail(w, err)
		return
	}
	redirect(w, r, back(r, me), "unclaimed")
}
