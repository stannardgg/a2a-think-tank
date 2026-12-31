package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func registerConclusionCards(v1 *gin.RouterGroup, deps Dependencies) {
	if deps.ConclusionCardSvc != nil {
		v1.POST("/conversations/:id/conclusion-cards", func(c *gin.Context) {
			var in service.GenerateConclusionCardInput
			if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			card, err := deps.ConclusionCardSvc.Generate(c.Request.Context(), c.Param("id"), in)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			if in.Async {
				c.JSON(http.StatusAccepted, card)
				return
			}
			c.JSON(http.StatusCreated, card)
		})

		v1.GET("/conversations/:id/conclusion-cards", func(c *gin.Context) {
			limit, ok := parseLimitParam(c, 50)
			if !ok {
				return
			}
			cards, err := deps.ConclusionCardSvc.List(c.Request.Context(), c.Param("id"), limit)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"items": cards})
		})

		v1.GET("/conclusion-cards/:cardId", func(c *gin.Context) {
			card, err := deps.ConclusionCardSvc.Get(c.Request.Context(), c.Param("cardId"))
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, card)
		})

		v1.PATCH("/conclusion-cards/:cardId", func(c *gin.Context) {
			var in service.UpdateConclusionCardInput
			if err := c.ShouldBindJSON(&in); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			card, err := deps.ConclusionCardSvc.Update(c.Request.Context(), c.Param("cardId"), in)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, card)
		})

		v1.DELETE("/conclusion-cards/:cardId", func(c *gin.Context) {
			if err := deps.ConclusionCardSvc.Delete(c.Request.Context(), c.Param("cardId")); err != nil {
				writeServiceErr(c, err)
				return
			}
			c.Status(http.StatusNoContent)
		})

		v1.GET("/conclusion-cards/:cardId/export", func(c *gin.Context) {
			format := c.DefaultQuery("format", "markdown")
			data, contentType, filename, err := deps.ConclusionCardSvc.Export(c.Request.Context(), c.Param("cardId"), format)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
			if disposition == "" {
				disposition = "attachment"
			}
			c.Header("Content-Disposition", disposition)
			c.Data(http.StatusOK, contentType, data)
		})

		v1.POST("/conclusion-cards/:cardId/promote-memories", func(c *gin.Context) {
			var in service.PromoteMemoriesInput
			if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			mems, err := deps.ConclusionCardSvc.PromoteMemories(c.Request.Context(), c.Param("cardId"), in)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusCreated, gin.H{"items": mems})
		})
	}

	if deps.ReplaySvc != nil {
		v1.GET("/conversations/:id/replay", func(c *gin.Context) {
			timeline, err := deps.ReplaySvc.BuildTimeline(
				c.Request.Context(),
				c.Param("id"),
				strings.TrimSpace(c.Query("card_id")),
				strings.TrimSpace(c.Query("from_msg_id")),
				strings.TrimSpace(c.Query("to_msg_id")),
			)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, timeline)
		})
	}
}
