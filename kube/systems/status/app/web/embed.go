// Package web embarque le front buildé par Vite (web/dist) dans le binaire Go.
// `npm run build` doit précéder `go build` (le Dockerfile le fait) ; sans build, dist/
// ne contient que .gitkeep et la page renvoie 404.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
