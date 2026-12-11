package api

import (
	"errors"
	"fmt"
	"sni-gateway/internal/db"
	"sni-gateway/internal/models"
	"sni-gateway/internal/services"
	"time"

	"github.com/gofiber/fiber/v2"
)

type PublishHandler struct {
	generator services.Publisher
}

func NewPublishHandler(gen services.Publisher) *PublishHandler {
	return &PublishHandler{generator: gen}
}

func (h *PublishHandler) Preview(c *fiber.Ctx) error {
	config, err := h.generator.Preview()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"config": config})
}

func (h *PublishHandler) Status(c *fiber.Ctx) error {
	pending, err := h.generator.HasPendingChanges()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"pending": pending})
}

func (h *PublishHandler) Validate(c *fiber.Ctx) error {
	_, err := h.generator.Preview()
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"valid": false, "error": err.Error()})
	}
	return c.JSON(fiber.Map{"valid": true})
}

func (h *PublishHandler) Apply(c *fiber.Ctx) error {
	config, err := h.generator.Apply()
	if err != nil {
		h.recordHistory("failed", err.Error(), config)
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	h.recordHistory("success", "config applied successfully", config)
	return c.JSON(fiber.Map{"message": "routes published"})
}

func (h *PublishHandler) Revisions(c *fiber.Ctx) error {
	archive, ok := h.generator.(interface {
		Revisions() ([]services.Revision, error)
	})
	if !ok {
		return c.JSON([]services.Revision{})
	}
	list, err := archive.Revisions()
	if err != nil {
		return err
	}
	return c.JSON(list)
}

func (h *PublishHandler) Rollback(c *fiber.Ctx) error {
	id := c.Query("revision")
	var err error
	message := "rolled back to previous config"
	if id == "" {
		err = h.generator.Rollback()
	} else if archive, ok := h.generator.(interface{ RollbackRevision(string) error }); ok {
		err = archive.RollbackRevision(id)
		message = "restored route revision " + id
	} else {
		err = services.ErrUnavailableRevision
	}
	if err != nil {
		if errors.Is(err, services.ErrUnavailableRevision) {
			return c.Status(409).JSON(fiber.Map{"code": "revision_unavailable", "error": err.Error()})
		}
		h.recordHistory("failed", "rollback failed: "+err.Error(), "")
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	h.recordHistory("rollback", message, "")
	return c.JSON(fiber.Map{"message": message})
}

func (h *PublishHandler) History(c *fiber.Ctx) error {
	var history []models.PublishHistory
	if err := db.DB.Select("id", "version", "status", "message", "created_at").Order("created_at DESC").Limit(50).Find(&history).Error; err != nil {
		return err
	}
	return c.JSON(history)
}

func (h *PublishHandler) recordHistory(status, message, config string) {
	version := fmt.Sprintf("v%d", time.Now().UnixNano())
	h.generator.WriteHistory(version, status, message, config)
}

// Read all counters and the latest publication in a single PostgreSQL snapshot.
// The aggregate always returns one row, including on a fresh installation.
const dashboardQuery = `
SELECT
    (SELECT count(*) FROM rules WHERE enabled AND source = 'manual') AS rule_count,
    (SELECT count(*) FROM subscriptions WHERE enabled) AS sub_count,
    totals.exit_count, totals.running_exit_count,
    latest.id, latest.version, latest.status, latest.message, latest.created_at
FROM (
    SELECT count(*) FILTER (WHERE enabled) AS exit_count,
           count(*) FILTER (WHERE status = 'running') AS running_exit_count
    FROM exits
) AS totals
LEFT JOIN (
    SELECT id, version, status, message, created_at
    FROM publish_histories
    ORDER BY created_at DESC, id DESC
    LIMIT 1
) AS latest ON TRUE`

type dashboardSnapshot struct {
	RuleCount        int64                 `json:"rule_count"`
	SubCount         int64                 `json:"sub_count"`
	ExitCount        int64                 `json:"exit_count"`
	RunningExitCount int64                 `json:"running_exit_count"`
	LastPublish      models.PublishHistory `json:"last_publish" gorm:"embedded"`
}

func (s *Server) dashboardStats(c *fiber.Ctx) error {
	var stats dashboardSnapshot
	if err := db.DB.WithContext(c.UserContext()).Raw(dashboardQuery).Find(&stats).Error; err != nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "Gateway statistics are temporarily unavailable",
		})
	}

	return c.JSON(fiber.Map{
		"rule_count":         stats.RuleCount,
		"sub_count":          stats.SubCount,
		"exit_count":         stats.ExitCount,
		"running_exit_count": stats.RunningExitCount,
		"last_publish":       stats.LastPublish,
		"tls":                s.ingress.TLSStats(),
	})
}
