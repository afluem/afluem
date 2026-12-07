import starlight from "@astrojs/starlight";
import { defineConfig, passthroughImageService } from "astro/config";
import starlightLinksValidator from "starlight-links-validator";
import starlightOpenAPI, { openAPISidebarGroups } from "starlight-openapi";

export default defineConfig({
  site: "https://docs.afluem.com",
  base: "/docs",
  trailingSlash: "always",
  image: { service: passthroughImageService() },
  telemetry: false,
  integrations: [
    starlight({
      title: "Afluem",
      description:
        "The open-source email infrastructure platform: delivery, IPs, warm-up and deliverability on your own servers.",
      logo: { src: "./src/assets/logo.svg" },
      favicon: "/favicon.svg",
      customCss: ["./src/styles/custom.css"],
      social: [{ icon: "github", label: "GitHub", href: "https://github.com/afluem/afluem" }],
      plugins: [
        starlightOpenAPI([
          { base: "api-reference", schema: "./api-reference/openapi.yaml", sidebar: { label: "API reference", collapsed: true } },
        ]),
        starlightLinksValidator({ errorOnLocalLinks: false, exclude: ["/docs/api-reference/", "/docs/api-reference/**"] }),
      ],
      sidebar: [
        { label: "Get started", items: ["index", "quickstart", "glossary"] },
        { label: "Guides", items: ["guides/send-email", "guides/sdks", "guides/smtp", "guides/tracking", "guides/errors", "guides/compatibility", "guides/migrate-from-resend", "guides/migrate-from-sendgrid", "guides/migrate-from-postmark", "guides/migrate-from-mailgun"] },
        {
          label: "Self-hosting",
          items: [
            "self-hosting/configuration",
            "self-hosting/kubernetes",
            "self-hosting/aws-terraform",
            "self-hosting/amazon-ec2",
            "self-hosting/amazon-ses",
            "self-hosting/upgrading",
            "self-hosting/backup",
            "self-hosting/architecture",
          ],
        },
        {
          label: "Console",
          items: [
            "console",
            "console/overview",
            "console/messages",
            "console/queues",
            "console/metrics",
            "console/dmarc",
            "console/tls-reports",
            "console/reports",
            "console/domains",
            "console/ips",
            "console/suppressions",
            "console/webhooks",
            "console/developers",
            {
              label: "Settings",
              items: [
                "console/settings/instance",
                "console/settings/sending-limits",
                "console/settings/providers",
                "console/settings/api-keys",
                "console/settings/mcp",
                "console/settings/sign-up",
              ],
            },
          ],
        },
        { label: "Contributing", items: ["contributing/development"] },
        ...openAPISidebarGroups,
      ],
    }),
  ],
});
