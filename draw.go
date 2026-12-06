package main

import (
	"errors"
	"math/rand/v2"
)

var ErrNoSolution = errors.New("no existe un sorteo válido con esas restricciones")

// Draw asigna a cada participante (giver) un receptor distinto: nadie se
// regala a sí mismo ni a alguien con quien tenga una exclusión (p. ej. su pareja).
//
// Primero intenta muestreo por rechazo, que da una distribución uniforme sobre
// todos los sorteos válidos (sin exclusiones converge en ~e intentos). Si las
// restricciones son tan estrictas que no encuentra nada, cae a backtracking
// para decidir de forma exacta si existe solución.
func Draw(ids []int64, excluded func(a, b int64) bool, rng *rand.Rand) (map[int64]int64, error) {
	n := len(ids)
	if n < 2 {
		return nil, ErrNoSolution
	}
	allowed := func(g, r int64) bool { return g != r && !excluded(g, r) }

	perm := make([]int64, n)
	copy(perm, ids)
	for range 20000 {
		rng.Shuffle(n, func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
		ok := true
		for i := range n {
			if !allowed(ids[i], perm[i]) {
				ok = false
				break
			}
		}
		if ok {
			out := make(map[int64]int64, n)
			for i := range n {
				out[ids[i]] = perm[i]
			}
			return out, nil
		}
	}

	// Fallback exacto: backtracking con orden aleatorio de candidatos.
	out := make(map[int64]int64, n)
	used := make(map[int64]bool, n)
	var solve func(i int) bool
	solve = func(i int) bool {
		if i == n {
			return true
		}
		g := ids[i]
		for _, k := range rng.Perm(n) {
			r := ids[k]
			if used[r] || !allowed(g, r) {
				continue
			}
			used[r], out[g] = true, r
			if solve(i + 1) {
				return true
			}
			used[r] = false
			delete(out, g)
		}
		return false
	}
	if !solve(0) {
		return nil, ErrNoSolution
	}
	return out, nil
}
