import { createFileRoute } from "@tanstack/react-router";
import { RottenApp } from "@/components/rotten/app";

export const Route = createFileRoute("/")({ component: RottenApp });
