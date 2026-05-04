package server

import (
	"github.com/gofiber/fiber/v2"
	axonserver "github.com/tyrohunt/axon/server"
)

type Config = axonserver.Config

func New(cfg Config) *fiber.App { return axonserver.New(cfg) }
