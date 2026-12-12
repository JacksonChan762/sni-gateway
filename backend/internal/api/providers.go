package api

import (
	"sni-gateway/internal/catalog"
	"sni-gateway/internal/catalogcache"
	"sni-gateway/internal/provider"

	"github.com/gofiber/fiber/v2"
)

func listVPNProviders(c *fiber.Ctx) error {
	providers, commit, err := catalog.ListProviders()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	filtered := make([]catalog.Provider, 0, len(providers))
	for _, item := range providers {
		if provider.Native(item.Name) {
			filtered = append(filtered, item)
		}
	}
	return c.JSON(fiber.Map{"providers": filtered, "source_commit": commit})
}

func searchVPNServers(c *fiber.Ctx) error {
	page, err := catalog.Search(c.Query("provider"), c.Query("protocol"), c.Query("country"), c.Query("query"), c.QueryInt("offset", 0), c.QueryInt("limit", 50))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(page)
}

func listVPNLocations(c *fiber.Ctx) error {
	locations, err := catalog.ListLocations(c.Query("provider"), c.Query("protocol"), c.Query("country"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(locations)
}

// SetSharedCatalogCache is a startup injection point for an optional shared
// store. Call only before Listen. Passing nil retains local caching.
func (s *Server) SetSharedCatalogCache(store catalogcache.Shared) {
	s.catalog = catalogcache.New(store)
}

// Only explicitly registered, authenticated catalog reads pass through here.
// Authoritative handlers still validate parameters and generate every miss.
func (s *Server) cacheCatalog(kind string, next fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		data, err := catalog.Load()
		if err != nil {
			return next(c)
		}
		q := catalogcache.Query{Kind: kind, Revision: data.SourceCommit}
		if kind != "providers" {
			q.Provider = c.Query("provider")
			q.Protocol = c.Query("protocol")
			q.Country = c.Query("country")
		}
		if kind == "servers" {
			q.Search = c.Query("query")
			q.Offset = c.QueryInt("offset", 0)
			q.Limit = c.QueryInt("limit", 50)
		}
		if body := s.catalog.Get(c.UserContext(), q); body != nil {
			c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			return c.Send(body)
		}
		if err := next(c); err != nil {
			return err
		}
		if c.Response().StatusCode() == fiber.StatusOK {
			// A catalog refresh between Load and next causes a revision
			// mismatch. Put skips that value instead of poisoning either key.
			s.catalog.Put(c.UserContext(), q, c.Response().Body())
		}
		return nil
	}
}
