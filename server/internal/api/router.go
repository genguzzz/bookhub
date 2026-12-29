// Package api is the HTTP layer: every route of docs/API.md, registered here and nowhere else.
// Handlers decode, call a service package and encode; logic lives in the services.
package api

import (
	"database/sql"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"bookhub/internal/ai"
	"bookhub/internal/auth"
	"bookhub/internal/config"
	"bookhub/internal/kosync"
	"bookhub/internal/library"
	"bookhub/internal/logx"
	"bookhub/internal/metadata"
	"bookhub/internal/opds"
	"bookhub/internal/sources"
	"bookhub/internal/tasks"
	"bookhub/internal/updates"
	"bookhub/internal/webui"
)

var log = logx.Logger("api")

type Server struct {
	Version   string
	StartedAt time.Time
	Cfg       *config.Config
	DB        *sql.DB
	Auth      *auth.Service
	Hub       *tasks.Hub
	Tasks     *tasks.Manager
	Library   *library.Manager
	Meta      *metadata.Registry
	Sources   *sources.Registry
	OPDS      *opds.Handler
	KOSync    *kosync.Handler
	Updates   *updates.Store
	AI        *ai.Service

	coverOnce sync.Once
	covers    *covers // disk cache of proxied source covers
}

// cors lets pages of other origins call the API with a bearer token: the app's reader page is a file:// page and
// reads book files in ranges (docs/API.md "CORS"). No credentials mode, so session cookies never go cross-origin.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") == "" {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Expose-Headers", "Content-Range, Content-Length, Accept-Ranges, ETag, Content-Type")
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE")
			h.Set("Access-Control-Allow-Headers", "Authorization, Range, Content-Type, If-None-Match, X-Share-Password")
			h.Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP, middleware.Recoverer, requestLog, cors)

	r.Route("/api", func(r chi.Router) {
		// public (registration needs an invite code)
		r.Get("/health", s.health)
		r.Get("/auth/state", s.authState)
		r.Post("/auth/setup", s.authSetup)
		r.Post("/auth/login", s.authLogin)
		single := s.sso()
		r.Handle("/auth/sso", single)
		r.Handle("/auth/sso/*", single)
		r.Post("/auth/register", s.authRegister)
		r.Post("/logs", s.logUpload) // works signed out too: a crash can happen before login
		// share links: the token is the access (docs/API.md "Shares")
		r.Get("/public/shares/{token}", handle(s.publicShare))
		r.Get("/public/shares/{token}/books/{bookId}", handle(s.publicShareBook))
		r.Get("/public/shares/{token}/covers/{coverId}", s.publicShareCover)
		r.Get("/public/shares/{token}/files/{fileId}", s.publicShareFile)
		r.Get("/public/shares/{token}/files/{fileId}/pages/{index}", s.publicSharePage)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)

			r.Post("/auth/logout", s.authLogout)
			r.Get("/me", handle(s.me))
			r.Post("/me/library", handle(s.myLibraryAdd))
			r.Delete("/me/library/books/{id}", withID("id", s.myLibraryRemoveBook))
			r.Delete("/me/library/series/{id}", withID("id", s.myLibraryRemoveSeries))
			r.Put("/me/password", handle(s.changePassword))
			r.Get("/me/tokens", handle(s.tokens))
			r.Post("/me/tokens", handle(s.tokenCreate))
			r.Get("/feedback/kinds", handle(s.feedbackKindsList))
			r.Get("/feedback", handle(s.feedbackList))
			r.Post("/feedback", handle(s.feedbackCreate))
			r.Delete("/me/tokens/{id}", withID("id", s.tokenDelete))
			r.Get("/me/kosync", handle(s.kosyncGet))
			r.Put("/me/kosync", handle(s.kosyncPut))
			r.Get("/me/reader-settings", handle(s.readerSettingsGet))
			r.Put("/me/reader-settings", handle(s.readerSettingsPut))

			r.Get("/events", s.events)

			// libraries
			r.Get("/formats", handle(s.formatList))
			r.Get("/libraries", handle(s.libraries))
			r.Get("/libraries/{id}", withID("id", s.libraryGet))

			// books, series, people, tags, home, search
			r.Get("/home", handle(s.home))
			r.Get("/search", handle(s.search))
			r.Get("/books", handle(s.books))
			r.Get("/works", handle(s.works))
			r.Get("/books/{id}", withID("id", s.bookGet))
			r.Put("/books/{id}/cover", withID("id", s.bookCoverPut)) // source=upload is admin-only, checked in the handler
			r.Get("/books/{id}/reading", withID("id", s.reading))
			r.Get("/books/{id}/progress", s.progressGet)
			r.Put("/books/{id}/progress", withID("id", s.progressPut))
			r.Delete("/books/{id}/progress", withID("id", s.progressDelete))
			r.Post("/books/{id}/finished", withID("id", s.finished))
			r.Get("/books/{id}/annotations", withID("id", s.annotations))
			r.Post("/books/{id}/annotations", withID("id", s.annotationCreate))
			r.Get("/books/{id}/reader-settings", withID("id", s.bookSettingsGet))
			r.Put("/books/{id}/reader-settings", withID("id", s.bookSettingsPut))
			r.Delete("/books/{id}/reader-settings", withID("id", s.bookSettingsDelete))
			r.Get("/annotations", handle(s.allAnnotations))
			r.Patch("/annotations/{id}", withID("id", s.annotationUpdate))
			r.Delete("/annotations/{id}", withID("id", s.annotationDelete))
			r.Get("/covers/{coverId}", s.coverGet)
			r.Get("/metadata/providers", s.metadataProviders)

			r.Get("/files/{fileId}/content", s.fileContent(false))
			r.Get("/files/{fileId}/download", s.fileContent(true))
			r.Get("/files/{fileId}/link", withID("fileId", s.fileLink))
			r.Get("/files/{fileId}/pages", withID("fileId", s.filePages))
			r.Get("/files/{fileId}/pages/{index}", s.filePage)

			r.Get("/series", handle(s.seriesList))
			r.Get("/series/{id}", withID("id", s.seriesGet))
			r.Post("/series/{id}/check-updates", withID("id", s.seriesCheck))
			r.Get("/persons", handle(s.persons))
			r.Get("/persons/{id}", withID("id", s.personGet))
			r.Get("/tags", handle(s.tags))
			r.Get("/shares", handle(s.shares))
			r.Post("/shares", handle(s.shareCreate))
			r.Patch("/shares/{id}", withID("id", s.sharePatch))
			r.Delete("/shares/{id}", withID("id", s.shareDelete))
			r.Get("/genres", handle(s.genres))
			r.Get("/persons/{id}/photo", s.personPhoto)

			// collections, trash
			r.Get("/collections", handle(s.collections))
			r.Post("/collections", handle(s.collectionCreate))
			r.Patch("/collections/{id}", withID("id", s.collectionUpdate))
			r.Delete("/collections/{id}", withID("id", s.collectionDelete))
			r.Post("/collections/{id}/items", withID("id", s.collectionAdd))
			r.Delete("/collections/{id}/items", withID("id", s.collectionRemove))
			r.Put("/collections/{id}/order", withID("id", s.collectionOrder))

			// online sources
			r.Get("/sources", s.sourcesList)
			r.Get("/sources/{id}", s.sourceGet)
			r.Get("/sources/{id}/search", handle(s.sourceSearch))
			r.Get("/sources/{id}/explore", handle(s.sourceSections))
			r.Get("/sources/{id}/explore/{sectionId}", handle(s.sourceExplore))
			r.Get("/sources/{id}/items/{itemId}", handle(s.sourceItem))
			r.Get("/sources/{id}/items/{itemId}/find", handle(s.sourceItemFind))
			r.Get("/sources/{id}/items/{itemId}/chapters/{chapterId}/pages", handle(s.sourceChapterPages))
			r.Get("/sources/{id}/page", s.sourcePage)
			r.Get("/sources/{id}/cover", s.sourceCover)

			// downloads, tasks, ingest
			r.Post("/downloads", s.download)
			r.Get("/tasks", s.tasksList)
			r.Get("/tasks/{id}", withID("id", s.taskGet))
			r.Post("/tasks/{id}/cancel", withID("id", s.taskCancel))
			r.Post("/tasks/{id}/retry", withID("id", s.taskRetry))
			r.Delete("/tasks/{id}", withID("id", s.taskDelete))
			r.Delete("/tasks", handle(s.tasksClear))
			r.Get("/ingest", handle(s.ingestList))
			r.Post("/ingest/upload", handle(s.ingestUpload))
			r.Patch("/ingest/{id}", withID("id", s.ingestPatch))
			r.Post("/ingest/{id}/approve", withID("id", s.ingestApprove))
			r.Post("/ingest/{id}/reject", withID("id", s.ingestReject))
			r.Get("/ingest/{id}/cover", s.ingestCover)

			// AI assistant (docs/AI.md)
			r.Post("/ai/chat", s.aiChat)
			r.Get("/ai/chats", handle(s.aiChats))
			r.Get("/ai/chats/{id}", withID("id", s.aiChatGet))
			r.Get("/ai/chats/{id}/stream", s.aiChatStream)
			r.Post("/ai/chats/{id}/stop", withID("id", s.aiChatStop))
			r.Delete("/ai/chats/{id}", withID("id", s.aiChatDelete))
			r.Get("/ai/notes", handle(s.aiNotes))
			r.Post("/ai/notes", handle(s.aiNoteAdd))
			r.Delete("/ai/notes/{id}", withID("id", s.aiNoteDelete))
			r.Get("/ai/options", handle(s.aiOptions))
			r.Get("/ai/status", handle(s.aiStatus))

			// admin only
			r.Group(func(r chi.Router) {
				r.Use(requireAdmin)
				r.Get("/admin/users", handle(s.adminUsers))
				r.Post("/admin/users", handle(s.adminUserCreate))
				r.Patch("/admin/users/{id}", withID("id", s.adminUserPatch))
				r.Delete("/admin/users/{id}", withID("id", s.adminUserDelete))
				r.Get("/admin/stats", handle(s.adminStats))
				r.Get("/admin/invites", handle(s.adminInvites))
				r.Post("/admin/invites", handle(s.adminInviteCreate))
				r.Patch("/admin/invites/{id}", withID("id", s.adminInvitePatch))
				r.Delete("/admin/invites/{id}", withID("id", s.adminInviteDelete))
				// the store itself: trash and delete affect everyone (docs/MULTIUSER.md §1)
				r.Delete("/books/{id}", withID("id", s.bookDelete))
				r.Get("/trash", handle(s.trash))
				r.Post("/trash/{bookId}/restore", withID("bookId", s.trashRestore))
				// editing shared store data (metadata, covers, series): one copy for every user
				r.Patch("/books/{id}", withID("id", s.bookPatch))
				r.Delete("/books/{id}/cover", withID("id", s.bookCoverDelete))
				r.Post("/books/{id}/metadata/search", withID("id", s.metadataSearch))
				r.Post("/books/{id}/metadata/apply", withID("id", s.metadataApply))
				r.Post("/books/{id}/refresh", withID("id", s.bookRefresh))
				r.Patch("/series/{id}", withID("id", s.seriesPatch))
				r.Put("/series/{id}/relations", withID("id", s.seriesRelationPut))
				r.Delete("/series/{id}/relations/{relatedId}", withID("id", s.seriesRelationDelete))
				r.Post("/libraries", handle(s.libraryCreate))
				r.Patch("/libraries/{id}", withID("id", s.libraryUpdate))
				r.Delete("/libraries/{id}", withID("id", s.libraryDelete))
				r.Post("/libraries/{id}/scan", withID("id", s.libraryScan))
				r.Get("/fs/dirs", handle(s.fsDirs))
				r.Delete("/trash", handle(s.trashPurge))
				r.Put("/sources/{id}/settings", handle(s.sourceSettingsPut))
				r.Post("/sources/{id}/enabled", handle(s.sourceEnabled))
				r.Post("/sources/{id}/actions/{actionId}", handle(s.sourceAction))
				r.Post("/sources/scripts", handle(s.sourceScriptInstall))
				r.Delete("/sources/{id}", handle(s.sourceRemove))
				r.Get("/system", handle(s.system))
				r.Post("/admin/updates", handle(s.updatePublish))
				r.Get("/admin/updates", handle(s.updateList))
				r.Get("/admin/logs", handle(s.logList))
				r.Get("/admin/logs/{id}", s.logGet)
				r.Post("/system/cache/clear", handle(s.cacheClear))
			})
		})
	})

	// the assistant's per-turn tools for agentd's CLI: loopback only, never through nginx (docs/AI.md)
	r.Handle("/internal/mcp/*", s.AI.MCP)
	r.Mount("/opds", s.basicAuth(s.OPDS.Routes()))
	r.Mount("/kosync", s.KOSync.Routes())
	r.Get("/updates/manifest", s.Updates.ServeManifest)
	r.Handle("/updates/assets/*", http.StripPrefix("/updates/assets", s.Updates.ServeAssets()))
	r.Handle("/reader/*", http.StripPrefix("/reader", webui.Reader()))
	r.Handle("/*", webui.SPA(s.shareHead))
	s.AI.API = r // the assistant's tools call these routes in-process as the asking user
	return r
}
