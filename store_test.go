package main

import (
	"context"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustParticipants(t *testing.T, s *Store, eventID int64, names ...string) []Participant {
	t.Helper()
	ctx := context.Background()
	for _, n := range names {
		if err := s.AddParticipant(ctx, eventID, n); err != nil {
			t.Fatal(err)
		}
	}
	ps, _ := s.Participants(ctx, eventID)
	return ps // ordenados por nombre
}

// La regla central: el dueño nunca sabe qué está apartado; terceros saben que
// está apartado pero no por quién; quien apartó lo ve como suyo.
func TestVisibilityRules(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	e, _ := s.CreateEvent(ctx, "Navidad", "", "")
	ps := mustParticipants(t, s, e.ID, "Ana", "Beto", "Carla")
	ana, beto, carla := ps[0], ps[1], ps[2]

	s.AddItem(ctx, beto.ID, "Libro", "", "", "")
	items, _ := s.ListItems(ctx, beto.ID, beto.ID)
	itemID := items[0].ID

	if err := s.Claim(ctx, ana, itemID); err != nil {
		t.Fatal(err)
	}
	if err := s.Claim(ctx, carla, itemID); !errors.Is(err, ErrAlreadyClaimed) {
		t.Fatalf("doble claim: %v", err)
	}
	if err := s.Claim(ctx, beto, itemID); err == nil {
		t.Fatal("el dueño no debe poder apartar su propio item")
	}

	check := func(viewer Participant, want ClaimStatus, wantLen int) {
		t.Helper()
		got, _ := s.ListItems(ctx, viewer.ID, beto.ID)
		if len(got) != wantLen {
			t.Fatalf("%s ve %d items, quería %d", viewer.Name, len(got), wantLen)
		}
		if wantLen > 0 && got[0].Status != want {
			t.Fatalf("%s ve status %d, quería %d", viewer.Name, got[0].Status, want)
		}
	}
	check(beto, ClaimHidden, 1)
	check(ana, ClaimByMe, 1)
	check(carla, ClaimByOther, 1)

	// Editar después del claim: sólo quien apartó ve la advertencia.
	s.UpdateItem(ctx, beto.ID, itemID, "Libro (pasta dura)", "", "", "")
	if got, _ := s.ListItems(ctx, ana.ID, beto.ID); !got[0].EditedAfterClaim {
		t.Fatal("Ana debería ver que se editó")
	}
	if got, _ := s.ListItems(ctx, carla.ID, beto.ID); got[0].EditedAfterClaim {
		t.Fatal("Carla no debería ver esa marca")
	}

	// Borrar un item apartado: funciona igual para el dueño (no revela nada),
	// desaparece para todos excepto para quien lo apartó.
	if err := s.DeleteItem(ctx, beto.ID, itemID); err != nil {
		t.Fatal(err)
	}
	check(beto, 0, 0)
	check(carla, 0, 0)
	got, _ := s.ListItems(ctx, ana.ID, beto.ID)
	if len(got) != 1 || !got[0].Deleted {
		t.Fatalf("Ana debería ver el item marcado como borrado: %+v", got)
	}
	if err := s.Claim(ctx, carla, itemID); err == nil {
		t.Fatal("no se debe poder apartar un item borrado")
	}
}

func TestClaimAcrossEventsRejected(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	e1, _ := s.CreateEvent(ctx, "A", "", "")
	e2, _ := s.CreateEvent(ctx, "B", "", "")
	p1 := mustParticipants(t, s, e1.ID, "Ana")[0]
	p2 := mustParticipants(t, s, e2.ID, "Beto")[0]
	s.AddItem(ctx, p1.ID, "x", "", "", "")
	items, _ := s.ListItems(ctx, p1.ID, p1.ID)
	if err := s.Claim(ctx, p2, items[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim entre eventos: %v", err)
	}
}

func TestDrawPersistsAndLocks(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	e, _ := s.CreateEvent(ctx, "Navidad", "", "")
	ps := mustParticipants(t, s, e.ID, "Ana", "Beto")
	if err := s.Draw(ctx, e.ID); !errors.Is(err, ErrTooFew) {
		t.Fatalf("con 2: %v", err)
	}
	ps = mustParticipants(t, s, e.ID, "Carla", "Dani")
	s.AddExclusion(ctx, e.ID, ps[0].ID, ps[1].ID) // Ana ↔ Beto
	if err := s.Draw(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, p := range ps {
		r, err := s.ReceiverOf(ctx, p.ID)
		if err != nil || r == nil || r.ID == p.ID || seen[r.ID] {
			t.Fatalf("asignación inválida para %s: %+v %v", p.Name, r, err)
		}
		if (p.ID == ps[0].ID && r.ID == ps[1].ID) || (p.ID == ps[1].ID && r.ID == ps[0].ID) {
			t.Fatal("se violó la exclusión")
		}
		seen[r.ID] = true
	}
	if err := s.AddParticipant(ctx, e.ID, "Eva"); !errors.Is(err, ErrAlreadyDrawn) {
		t.Fatalf("agregar tras sorteo: %v", err)
	}
	s.Undraw(ctx, e.ID)
	if r, _ := s.ReceiverOf(ctx, ps[0].ID); r != nil {
		t.Fatal("undraw no limpió")
	}
}

func TestDrawAlgorithm(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	ids := []int64{1, 2, 3, 4, 5, 6}
	// Exclusiones fuertes: 1-2, 3-4, 5-6 son parejas.
	ex := func(a, b int64) bool {
		if a > b {
			a, b = b, a
		}
		return (a == 1 && b == 2) || (a == 3 && b == 4) || (a == 5 && b == 6)
	}
	for range 500 {
		m, err := Draw(ids, ex, rng)
		if err != nil {
			t.Fatal(err)
		}
		used := map[int64]bool{}
		for g, r := range m {
			if g == r || ex(g, r) || used[r] {
				t.Fatalf("inválido: %v", m)
			}
			used[r] = true
		}
	}
	// Imposible: 1 excluido de todos.
	_, err := Draw([]int64{1, 2, 3}, func(a, b int64) bool { return a == 1 || b == 1 }, rng)
	if !errors.Is(err, ErrNoSolution) {
		t.Fatalf("esperaba ErrNoSolution: %v", err)
	}
}
