// @ts-check
// Note: type annotations allow type checking and IDEs autocompletion
// https://ricard.dev/how-to-set-docs-as-homepage-for-docusaurus
// https://docusaurus.io/docs/api/themes/configuration#theme
// https://docusaurus.io/docs/markdown-features/code-blocks#line-highlighting
// https://github.com/FormidableLabs/prism-react-renderer/tree/master/packages/prism-react-renderer/src/themes

const path = require('path');
const { generateEditionIndex } = require('./scripts/editions/index.cjs');

// Generate before Docusaurus discovers docs, for builds and local previews alike.
generateEditionIndex(__dirname);

const lightCodeTheme = require('prism-react-renderer').themes.oneLight;
const darkCodeTheme = require('prism-react-renderer').themes.nightOwl;
const latestReleasePlugin = require('./plugins/fetch-latest-release');
const rehypeDtIds = require('./plugins/rehype-dt-ids');
const remarkStackExample = require('./plugins/remark-stack-example');
const remarkGithubAdmonitions = require('./plugins/remark-github-admonitions');
const { getBuildDate } = require('./plugins/build-timestamp');

const BASE_URL = '';
const DEPLOYMENT_HOST = process.env.DEPLOYMENT_HOST || 'atmos.tools';

/** @type {import('@docusaurus/types').Config} */
const config = {
    title: 'atmos',
    tagline: 'The runtime for infrastructure.',
    url: `https://${DEPLOYMENT_HOST}`,
    baseUrl: `${BASE_URL}/`,
    onBrokenLinks: 'throw',
    favicon: 'img/atmos-logo.png',

    // GitHub pages deployment config.
    // If you aren't using GitHub pages, you don't need these.
    organizationName: 'cloudposse',
    projectName: 'atmos',

    // Even if you don't use internalization, you can use this field to set useful
    // metadata like html lang.
    i18n: {
        defaultLocale: 'en',
        locales: ['en'],
    },

    scripts: [
    ],

    stylesheets: [
        {
            href: 'https://fonts.googleapis.com/css2?family=Geist:wght@100..900&family=Geist+Mono:wght@100..900&display=swap',
            rel: 'stylesheet',
        },
    ],

    plugins: [
        [
            'docusaurus-plugin-image-zoom', {},
        ],
        // Replaces the default og:image/twitter:image with a per-page card
        // (title + description) rendered after the build.
        path.resolve(__dirname, './plugins/social-cards'),
        [
            '@docusaurus/plugin-client-redirects', {
                redirects: [
                    // Policy guides belong in Reference, not the command list.
                    {from: '/cli/commands/terraform/plan-policies', to: '/policies/terraform-plan'},
                    {
                        from: '/changelog/starlark-yaml-values',
                        to: '/changelog/starlark-custom-commands'
                    },
                    // Preserve the original Rain migration guide URL.
                    {from: '/migration/from-rain', to: '/migration/rain'},
                    // Advanced Quick Start: "Configure Repository" + "Configure CLI"
                    // were merged into a single "Configure the Project" step.
                    {
                        from: '/quick-start/advanced/configure-repository',
                        to: '/quick-start/advanced/configure-project'
                    },
                    {
                        from: '/quick-start/advanced/configure-cli',
                        to: '/quick-start/advanced/configure-project'
                    },
                    {
                        from: '/brandkit',
                        to: '/media-kit'
                    },
                    {
                        from: '/blog',
                        to: '/changelog'
                    },
                    {
                        from: '/examples/aws-security-compliance',
                        to: '/gists/aws-security-compliance'
                    },
                    {
                        from: '/introduction',
                        to: '/intro'
                    },
                    // Redirects for introduction subpages
                    {from: '/introduction/faq', to: '/faq'},
                    {from: '/introduction/features', to: '/features'},
                    {from: '/introduction/use-cases', to: '/use-cases'},
                    {from: '/introduction/index', to: '/intro'},
                    {from: '/introduction/why-atmos/why-atmos', to: '/intro/why-atmos'},
                    // Redirects for integrations pages moved to cli/configuration
                    {from: '/integrations/atlantis', to: '/cli/configuration/integrations/atlantis'},
                    {from: '/integrations/integrations', to: '/cli/configuration/integrations'},
                    {from: '/cli/configuration/integrations/spacelift', to: '/deprecated/spacelift'},
                    // Legacy GitHub Actions redirected to native CI (deprecated)
                    {from: '/integrations/github-actions/affected-stacks', to: '/integrations/github-actions/deploy-affected'},
                    {from: '/integrations/github-actions/atmos-terraform-plan', to: '/integrations/github-actions/plan-on-pull-request'},
                    {from: '/integrations/github-actions/atmos-terraform-apply', to: '/integrations/github-actions/apply-on-merge'},
                    {from: '/integrations/github-actions/atmos-terraform-drift-detection', to: '/ci'},
                    {from: '/integrations/github-actions/atmos-terraform-drift-remediation', to: '/ci'},
                    // Vendored dependency management moved out of GitHub Actions integrations.
                    {from: '/integrations/github-actions/component-updater', to: '/cli/commands/vendor/vendor-update'},
                    {
                        from: '/reference/terraform-limitations',
                        to: '/intro/why-atmos'
                    },
                    // Core concepts main pages moved to top level
                    {from: '/core-concepts/stacks', to: '/stacks'},
                    {from: '/core-concepts/components', to: '/components'},
                    {from: '/core-concepts/components/terraform', to: '/components/terraform'},
                    {from: '/core-concepts/components/library', to: '/components'},
                    {from: '/core-concepts/custom-commands', to: '/cli/configuration/commands'},
                    // Backend documentation reorganization
                    {
                        from: '/core-concepts/components/terraform/state-backend',
                        to: '/components/terraform/remote-state'
                    },
                    {
                        from: '/core-concepts/components/terraform/remote-state',
                        to: '/components/terraform/remote-state'
                    },
                    {
                        from: '/components/terraform/backend-provisioning',
                        to: '/stacks/components/provision/backend'
                    },
                    // Component Catalog redirects for reorganization
                    {
                        from: '/design-patterns/component-catalog-with-mixins',
                        to: '/design-patterns/component-catalog/with-mixins'
                    },
                    {
                        from: '/design-patterns/component-catalog-template',
                        to: '/design-patterns/component-catalog/template'
                    },
                    // Redirects for template functions moved to /functions/template/
                    {
                        from: '/core-concepts/stacks/templates/functions/atmos.Component',
                        to: '/functions/template/atmos.Component'
                    },
                    {
                        from: '/core-concepts/stacks/templates/functions/atmos.GomplateDatasource',
                        to: '/functions/template/atmos.GomplateDatasource'
                    },
                    {
                        from: '/core-concepts/stacks/templates/functions/atmos.Store',
                        to: '/functions/template/atmos.Store'
                    },
                    // Redirects for YAML functions moved to /functions/yaml/
                    {
                        from: '/core-concepts/stacks/yaml-functions/env',
                        to: '/functions/yaml/env'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/exec',
                        to: '/functions/yaml/exec'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/include',
                        to: '/functions/yaml/include'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/include.raw',
                        to: '/functions/yaml/include.raw'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/repo-root',
                        to: '/functions/yaml/repo-root'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/store.get',
                        to: '/functions/yaml/store.get'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/store',
                        to: '/functions/yaml/store'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/template',
                        to: '/functions/yaml/template'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/terraform.output',
                        to: '/functions/yaml/terraform.output'
                    },
                    {
                        from: '/core-concepts/stacks/yaml-functions/terraform.state',
                        to: '/functions/yaml/terraform.state'
                    },
                    // Redirect for the YAML functions index page
                    {
                        from: '/core-concepts/stacks/yaml-functions',
                        to: '/functions'
                    },
                    // Redirect for the main functions index page
                    {
                        from: '/core-concepts/stacks/templates/functions',
                        to: '/functions'
                    },
                    // Alternative paths that might have been used
                    {
                        from: '/core-concepts/template-functions',
                        to: '/functions'
                    },
                    // Redirects for reorganized stack configuration pages
                    {
                        from: '/core-concepts/stacks/imports',
                        to: '/stacks/imports'
                    },
                    {
                        from: '/core-concepts/stacks/inheritance/inheritance',
                        to: '/howto/inheritance'
                    },
                    {
                        from: '/core-concepts/stacks/inheritance',
                        to: '/howto/inheritance'
                    },
                    {
                        from: '/stacks/inheritance',
                        to: '/howto/inheritance'
                    },
                    {
                        from: '/core-concepts/stacks/inheritance/mixins',
                        to: '/howto/mixins'
                    },
                    {
                        from: '/stacks/mixins',
                        to: '/howto/mixins'
                    },
                    {
                        from: '/core-concepts/stacks/overrides',
                        to: '/stacks/overrides'
                    },
                    {
                        from: '/core-concepts/stacks/dependencies',
                        to: '/stacks/dependencies/components'
                    },
                    {
                        from: '/core-concepts/stacks/hooks',
                        to: '/stacks/hooks'
                    },
                    {
                        from: '/core-concepts/stacks/catalogs',
                        to: '/howto/catalogs'
                    },
                    {
                        from: '/stacks/catalogs',
                        to: '/howto/catalogs'
                    },
                    // Redirects for workflow pages moved to top level
                    {
                        from: '/core-concepts/workflows',
                        to: '/workflows'
                    },
                    {
                        from: '/core-concepts/workflows/workflows',
                        to: '/workflows'
                    },
                    // Redirects for vendoring pages moved to top level
                    {
                        from: '/core-concepts/vendor',
                        to: '/vendor/'
                    },
                    {
                        from: '/core-concepts/vendor/vendor',
                        to: '/vendor/'
                    },
                    {
                        from: '/vendoring/vendor',
                        to: '/vendor/'
                    },
                    {
                        from: '/vendoring',
                        to: '/vendor/'
                    },
                    {
                        from: '/core-concepts/vendor/vendor-package',
                        to: '/vendor/component-manifest'
                    },
                    {
                        from: '/vendoring/component-manifest',
                        to: '/vendor/component-manifest'
                    },
                    {
                        from: '/core-concepts/vendor/vendor-lock',
                        to: '/vendor/vendor-config'
                    },
                    {
                        from: '/vendoring/vendor-manifest',
                        to: '/vendor/vendor-config'
                    },
                    {
                        from: '/vendor/config/vendor-config',
                        to: '/vendor/vendor-config'
                    },
                    // Redirects for validation pages moved to top level
                    {
                        from: '/core-concepts/validate',
                        to: '/validation/validating'
                    },
                    {
                        from: '/core-concepts/validate/validate',
                        to: '/validation/validating'
                    },
                    {
                        from: '/core-concepts/validate/json-schema',
                        to: '/validation/json-schema'
                    },
                    {
                        from: '/core-concepts/validate/opa',
                        to: '/validation/opa'
                    },
                    {
                        from: '/core-concepts/validate/editorconfig',
                        to: '/validation/editorconfig-validation'
                    },
                    {
                        from: '/core-concepts/validate/terraform-variables',
                        to: '/validation/terraform-variables'
                    },
                    // Redirects for template pages moved to top level
//                     {
//                         from: '/core-concepts/stacks/templates',
//                         to: '/templates/templates'
//                     },
                    {
                        from: '/core-concepts/stacks/templates/datasources',
                        to: '/templates/datasources'
                    },
                    // Additional core-concepts redirects for documentation links
                    {from: '/core-concepts/components/helmfile', to: '/components/helmfile'},
                    {from: '/core-concepts/stacks/naming', to: '/stacks/name'},
                    {from: '/core-concepts/stacks/templates', to: '/templates'},
                    {from: '/core-concepts/workflows/workflow-manifest', to: '/workflows'},
                    {from: '/core-concepts/vendoring', to: '/vendor/'},
                    {from: '/core-concepts/vendoring/vendor-manifest', to: '/vendor/vendor-config'},
                    // Redirects for directory renames: core-concepts → learn
                    {from: '/core-concepts/why-atmos', to: '/learn/why-atmos'},
                    {from: '/core-concepts/concepts-overview', to: '/learn/concepts-overview'},
                    {from: '/core-concepts/first-stack', to: '/learn/first-stack'},
                    {from: '/core-concepts/yaml-guide', to: '/learn/yaml'},
                    {from: '/learn/yaml-guide', to: '/learn/yaml'},
                    {from: '/core-concepts/imports-basics', to: '/learn/imports-basics'},
                    {from: '/core-concepts/inheritance-basics', to: '/learn/inheritance-basics'},
                    {from: '/core-concepts/organizing-stacks', to: '/learn/organizing-stacks'},
                    {from: '/core-concepts/connecting-components', to: '/learn/connecting-components'},
                    {from: '/core-concepts/next-steps', to: '/learn/next-steps'},
                    // Bare command overview routes
                    {from: '/cli/commands/auth', to: '/cli/commands/auth/usage'},
                    {from: '/cli/commands/ai', to: '/cli/commands/ai/usage'},
                    {from: '/cli/commands/toolchain', to: '/cli/commands/toolchain/usage'},
                    {from: '/cli/commands/scaffold', to: '/cli/commands/scaffold/usage'},
                    // Agent Skills docs consolidated onto the CLI command reference
                    {from: '/ai/agent-skills', to: '/cli/commands/ai/skill'},
                    {from: '/ai/skill-marketplace', to: '/cli/commands/ai/skill'},
                    // Terraform source command reorganization
                    {from: '/cli/commands/terraform/terraform-source', to: '/cli/commands/terraform/source'},
                    {from: '/cli/commands/terraform/terraform-source-pull', to: '/cli/commands/terraform/source/pull'},
                    {from: '/cli/commands/terraform/terraform-source-list', to: '/cli/commands/terraform/source/list'},
                    {from: '/cli/commands/terraform/terraform-source-describe', to: '/cli/commands/terraform/source/describe'},
                    {from: '/cli/commands/terraform/terraform-source-delete', to: '/cli/commands/terraform/source/delete'},
                    // Terraform generate command reorganization
                    {from: '/cli/commands/terraform/terraform-generate-backend', to: '/cli/commands/terraform/generate/backend'},
                    {from: '/cli/commands/terraform/terraform-generate-backends', to: '/cli/commands/terraform/generate/backends'},
                    {from: '/cli/commands/terraform/terraform-generate-varfile', to: '/cli/commands/terraform/generate/varfile'},
                    {from: '/cli/commands/terraform/terraform-generate-varfiles', to: '/cli/commands/terraform/generate/varfiles'},
                    // Legacy generate command paths (without terraform- prefix)
                    {from: '/cli/commands/terraform/generate-backend', to: '/cli/commands/terraform/generate/backend'},
                    {from: '/cli/commands/terraform/generate-backends', to: '/cli/commands/terraform/generate/backends'},
                    {from: '/cli/commands/terraform/generate-varfile', to: '/cli/commands/terraform/generate/varfile'},
                    {from: '/cli/commands/terraform/generate-varfiles', to: '/cli/commands/terraform/generate/varfiles'},
                    // Broken URLs referenced by LLMs — screenshot-confirmed 404s
                    {from: '/core-concepts/components/vendoring', to: '/vendor/'},
                    {from: '/core-concepts/vendor/component-management', to: '/vendor/vendor-config'},
                    {from: '/core-concepts/stacks/provisioning', to: '/stacks/components/provision/backend'},
                    {from: '/reference/schemas', to: '/cli/configuration/schemas'},
                    // Projects section moved to /projects/ and /cli/configuration/
                    {from: '/core-concepts/projects', to: '/projects/layout'},
                    {from: '/core-concepts/projects/configuration', to: '/cli/configuration-overview'},
                    {from: '/core-concepts/projects/configuration/terraform', to: '/cli/configuration/components/terraform'},
                    {from: '/core-concepts/projects/configuration/helmfile', to: '/cli/configuration/components/helmfile'},
                    {from: '/core-concepts/projects/configuration/packer', to: '/cli/configuration/components/packer'},
                    {from: '/core-concepts/projects/configuration/stores', to: '/cli/configuration/stores'},
                    {from: '/core-concepts/projects/setup-editor', to: '/projects/setup-editor'},
                    // Additional core-concepts/stacks sub-pages
                    {from: '/core-concepts/stacks/define-components', to: '/stacks/components'},
                    {from: '/core-concepts/stacks/settings', to: '/stacks/settings'},
                    {from: '/core-concepts/stacks/components', to: '/stacks/components'},
                    {from: '/core-concepts/stacks/backend', to: '/stacks/backend'},
                    {from: '/core-concepts/stacks/vars', to: '/stacks/vars'},
                    {from: '/core-concepts/stacks/env', to: '/stacks/env'},
                    {from: '/core-concepts/stacks/providers', to: '/stacks/providers'},
                    // Share data / remote state
                    {from: '/core-concepts/share-data', to: '/stacks/share-data'},
                    {from: '/core-concepts/share-data/remote-state', to: '/stacks/remote-state'},
                    // Additional vendor sub-pages
                    {from: '/core-concepts/vendor/component-manifest', to: '/vendor/component-manifest'},
                    {from: '/core-concepts/vendor/vendor-manifest', to: '/vendor/vendor-config'},
                    // Describe pages
                    {from: '/core-concepts/describe/component', to: '/cli/commands/describe/usage'},
                    // Additional component sub-pages
                    {from: '/core-concepts/components/packer', to: '/components/packer'},
                    {from: '/core-concepts/components/ansible', to: '/components/ansible'},
                ],
                // Blog posts moved from /blog/* to /changelog/* when the blog
                // plugin's routeBasePath changed. Redirect old /blog/<slug>
                // URLs (still bookmarked/indexed externally) to their current
                // /changelog/<slug> location.
                createRedirects(existingPath) {
                    // Scripting guides previously lived under /automation.
                    if (existingPath === '/scripting' || existingPath.startsWith('/scripting/')) {
                        return [existingPath.replace(/^\/scripting(?=\/|$)/, '/automation')];
                    }
                    if (existingPath === '/steps' || existingPath.startsWith('/steps/')) {
                        return [existingPath.replace(/^\/steps(?=\/|$)/, '/workflows/steps')];
                    }
                    if (existingPath.startsWith('/changelog/')) {
                        return [existingPath.replace('/changelog/', '/blog/')];
                    }
                    return undefined;
                },
            },
        ],
        [
            path.resolve(__dirname, './plugins/glossary-tooltips'), {
                docsDir: './docs/',
                termsDir: './docs/glossary/',
                glossaryFilepath: './docs/glossary/index.mdx',
        }],
        [
            'custom-loaders', {}
        ],
        [
            '@docusaurus/plugin-google-tag-manager',
            {
                containerId: 'GTM-KQ62MGX9',
            },
        ],
        [
            "posthog-docusaurus",
            {
              apiKey: "phc_uoINtjtkrInRNNYGdTU6VyFzEL2fWwB8le1xSxvSOjk",
              appUrl: "https://us.i.posthog.com",
              enableInDevelopment: false, // optional
            },
        ],
        [
            'docusaurus-plugin-sentry',
            {
              // docusaurus-plugin-sentry v2 interpolates this value verbatim into
              // https://js.sentry-cdn.com/<value>.min.js, so it must be the Sentry Loader
              // Script public key (the user-info part of the DSN), NOT the full DSN. Passing
              // the DSN produced a bogus URL that 404s and is CORS-blocked in the browser.
              DSN: 'b022344b0e7cc96f803033fff3b377ee',
            },
        ],
        [
            path.resolve(__dirname, 'plugins', 'fetch-latest-release'), {}
        ],
        [
            path.resolve(__dirname, 'plugins', 'fetch-github-stars'), {}
        ],
        [
            path.resolve(__dirname, 'plugins', 'blog-release-data'), {}
        ],
        [
            path.resolve(__dirname, 'plugins', 'doc-release-data'), {
                historicalPaths: [{
                    from: 'website/docs/steps',
                    to: 'website/docs/workflows/workflows/workflow/steps',
                }],
            }
        ],
        [
            path.resolve(__dirname, 'plugins', 'fetch-security-posture'), {}
        ],
        [
            path.resolve(__dirname, 'plugins', 'docusaurus-plugin-llms-txt'),
            {
                generateLlmsTxt: true,
                generateLlmsFullTxt: true,
                generatePerPageMarkdown: true,
                llmsTxtFilename: 'llms.txt',
                llmsFullTxtFilename: 'llms-full.txt',
                docsDir: 'docs',
                includeBlog: true,
                includeOrder: [
                    'intro/*',
                    'quick-start/*',
                    'install/*',
                    'learn/*',
                    'cli/*',
                ],
            },
        ],
        [
            path.resolve(__dirname, 'plugins', 'slide-notes-extractor'), {}
        ],
        [
            path.resolve(__dirname, 'plugins', 'file-browser'),
            {
                id: 'examples',
                sourceDir: '../examples',
                routeBasePath: '/examples',
                title: 'Examples',
                description: 'Explore Atmos example projects with stack configurations, components, and workflows',
                githubRepo: 'cloudposse/atmos',
                githubBranch: 'main',
                githubPath: 'examples',
            },
        ],
        [
            path.resolve(__dirname, 'plugins', 'file-browser'),
            {
                id: 'gists',
                sourceDir: '../gists',
                routeBasePath: '/gists',
                title: 'Gists',
                description: 'Gists are examples that demonstrate a concept, but are not actively maintained and may not work in your environment or current versions of Atmos without adaptations.',
                githubRepo: 'cloudposse/atmos',
                githubBranch: 'main',
                githubPath: 'gists',
                // Gist chapters, in display order (gist README front matter `tags:` assigns each gist).
                tagOrder: ['AWS', 'AI', 'CI/CD', 'Secrets', 'Hooks'],
                disclaimer: 'Gists are examples that demonstrate a concept, but are not actively maintained and may not work in your environment or current versions of Atmos without adaptations.',
            },
        ],
        [
            path.resolve(__dirname, 'plugins', 'file-browser'),
            {
                id: 'policies',
                sourceDir: '../policy-library',
                routeBasePath: '/policies/library',
                title: 'Policy Library',
                docsSidebar: 'cli',
                presentation: 'policies',
                description: 'Browse individual policies for Terraform plans, GitHub Actions context, and component lifecycle hooks.',
                githubRepo: 'cloudposse/atmos',
                githubBranch: 'main',
                githubPath: 'policy-library',
                tagOrder: ['Terraform', 'GitHub Actions', 'Lifecycle Hooks'],
                searchable: true,
                cardCtaLabel: 'View policy',
                enablePerPageMarkdown: true,
            },
        ],
        [
            path.resolve(__dirname, 'plugins', 'file-browser'),
            {
                id: 'skills',
                sourceDir: '../agent-skills/skills',
                routeBasePath: '/ai/skills',
                title: 'Agent Skills',
                description: 'Browse every Atmos agent skill — domain-specific knowledge that gives AI coding assistants deep, accurate understanding of Atmos conventions.',
                githubRepo: 'cloudposse/atmos',
                githubBranch: 'main',
                githubPath: 'agent-skills/skills',
                // Skill chapters, in display order (from each SKILL.md's metadata.category).
                tagOrder: [
                    'Core Configuration & Architecture',
                    'Orchestration Engines',
                    'Auth, Secrets & Compliance',
                    'AWS Integrations',
                    'CI/CD & Automation',
                    'State, Versioning & Provenance',
                    'Developer Tooling',
                    'Templates & Data',
                    'AI & MCP',
                    'Scaffolding & Init',
                ],
                searchable: true,
                cardIcon: 'graduation-cap',
                cardCtaLabel: 'Learn',
                enableCopyMarkdown: true,
                enablePerPageMarkdown: true,
                titleAsCode: true,
                installCommandLabel: 'Use this skill',
                installCommandTemplate: 'atmos ai skill install {name}',
            },
        ],
        [
            // Certifications (docs/prd/atmos-certifications.md). Drafts show only in development and in builds
            // with ATMOS_SHOW_DRAFT_CERTIFICATIONS=true (PR previews).
            path.resolve(__dirname, 'plugins', 'certifications'),
            {
                sourceDir: '../certifications',
                routeBasePath: '/certifications',
            },
        ],
    ],

    presets: [
        [
            'classic',
            /** @type {import('@docusaurus/preset-classic').Options} */
            ({
                docs: {
                    routeBasePath: '/',
                    sidebarPath: require.resolve('./sidebars.js'),
                    async sidebarItemsGenerator({defaultSidebarItemsGenerator, ...args}) {
                        // The default generator returns items already ordered by
                        // `sidebar_position` (then strips the position field).
                        const generated = await defaultSidebarItemsGenerator(args);

                        // Many reference pages use a YAML-key label (e.g. `commands`) while the
                        // human name lives in the doc title (e.g. "Custom Commands"). Attach the
                        // title so the sidebar filter can match either.
                        const titles = new Map(args.docs.map((doc) => [doc.id, doc.title]));
                        const attachTitles = (sidebarItems) =>
                            sidebarItems.map((item) => {
                                const docId =
                                    item.type === 'doc'
                                        ? item.id
                                        : item.type === 'category' && item.link && item.link.type === 'doc'
                                          ? item.link.id
                                          : undefined;
                                const title = docId && titles.get(docId);
                                const withTitle =
                                    title && title !== item.label
                                        ? {...item, customProps: {...item.customProps, title}}
                                        : item;
                                return item.type === 'category' && item.items
                                    ? {...withTitle, items: attachTitles(item.items)}
                                    : withTitle;
                            });
                        const items = attachTitles(generated);

                        // The step-by-step quick-start tutorials are a deliberate
                        // sequence, so honor `sidebar_position` for them by returning
                        // the default (position-ordered) output unchanged. Every other
                        // section keeps the established alphabetical-by-label ordering.
                        const dirName = (args.item && args.item.dirName) || '';
                        if (dirName.startsWith('quick-start/')) {
                            return items;
                        }

                        // Sort all sidebar items alphabetically by label,
                        // treating categories and docs equally so they interleave correctly.
                        const sortItems = (sidebarItems) => {
                            return sidebarItems
                                .map((item) => {
                                    if (item.type === 'category' && item.items) {
                                        return {...item, items: sortItems(item.items)};
                                    }
                                    return item;
                                })
                                .sort((a, b) => {
                                    const labelA = (a.label || '').toLowerCase();
                                    const labelB = (b.label || '').toLowerCase();
                                    return labelA.localeCompare(labelB);
                                });
                        };
                        return sortItems(items);
                    },
                    editUrl: ({versionDocsDirPath, docPath, locale}) => {
                        return `https://github.com/cloudposse/atmos/edit/main/website/${versionDocsDirPath}/${docPath}`;
                    },
                    exclude: ['README.md', '**/_*/**', '**/_*'],
                    remarkPlugins: [remarkGithubAdmonitions, remarkStackExample],
                    rehypePlugins: [rehypeDtIds],
                },
                pages: {remarkPlugins: [remarkStackExample]},
                blog: {
                    routeBasePath: 'changelog',
                    remarkPlugins: [remarkGithubAdmonitions, remarkStackExample],
                    showReadingTime: true,
                    postsPerPage: 'ALL',
                    blogSidebarCount: 'ALL',
                    blogSidebarTitle: 'All posts',
                    blogTitle: 'Atmos Changelog',
                    blogDescription: 'Release notes for Atmos',
                    include: ['**/*.{md,mdx}'],
                    editUrl: ({versionDocsDirPath, docPath, locale}) => {
                        return `https://github.com/cloudposse/atmos/edit/main/website/${versionDocsDirPath}/${docPath}`;
                    },
                    exclude: ['README.md'],
                    blogSidebarTitle: 'Recent Changes',
                    blogSidebarCount: 'ALL',
                    showReadingTime: true,
                },
                theme: {
                    customCss: require.resolve('./src/css/custom.css'),
                },

            }),
        ],
    ],
    themeConfig:
    /** @type {import('@docusaurus/preset-classic').ThemeConfig} */
        ({
            // Default Open Graph / Twitter card image. Generated at build time by
            // scripts/generate-social-card.mjs (gitignored). The social-cards plugin
            // swaps it for a per-page card after the build.
            image: 'img/social-card.png',
            docs: {
                sidebar: {
                    hideable: true,
                    autoCollapseCategories: false,
                },
            },
            navbar: {
                title: 'atmos',
                logo: {
                    alt: 'Atmos Logo',
                    src: '/img/atmos-logo.svg',
                    srcDark: '/img/atmos-logo-bw.svg',
                    href: '/',
                    target: '_self',
                    height: 36
                },
                items: [
                    // Secondary links (Latest Release, Community, Roadmap)
                    // moved to the site-wide footer to declutter the navbar.
                    // See src/theme/Footer/.
                    {
                        type: 'doc',
                        docId: 'learn/index',
                        position: 'left',
                        label: 'Learn',
                    },
                    {
                        type: 'docSidebar',
                        sidebarId: 'cli',
                        position: 'left',
                        label: 'Reference'
                    },
                    {
                        to: '/examples',
                        position: 'left',
                        label: 'Examples'
                    },
                    // GitHub stars badge
                    {
                        type: 'custom-github-stars',
                        position: 'right',
                    },
                    // Algolia search configuration
                    {
                        type: 'search',
                        position: 'right',
                    },
                    {
                        href: 'https://github.com/cloudposse/atmos',
                        position: 'right',
                        className: 'header-github-link',
                        'aria-label': 'GitHub repository',
                    },
                    {
                        label: 'Changelog',
                        position: 'right',
                        to: '/changelog',
                        activeBaseRegex: '^/(changelog|roadmap)(/|$)',
                    },
                    {
                        to: '/pro',
                        label: 'Pro',
                        position: 'right',
                        className: 'button button--primary navbar-cta-button'
                    }
                ],
            },
            prism: {
                theme: lightCodeTheme,
                darkTheme: darkCodeTheme,
                // https://prismjs.com/#supported-languages
                additionalLanguages: ['hcl', 'bash', 'yaml', 'json', 'toml', 'ini', 'docker', 'makefile', 'python', 'go']
            },
            algolia: {
                appId: process.env.ALGOLIA_APP_ID || '32YOERUX83',
                apiKey: process.env.ALGOLIA_SEARCH_API_KEY || '557985309adf0e4df9dcf3cb29c61928', // this is SEARCH ONLY API key and is not sensitive information
                indexName: process.env.ALGOLIA_INDEX_NAME || 'atmos.tools',
                contextualSearch: false,
                // DocSearch v4 Ask AI integration
                // https://docsearch.algolia.com/docs/v4/askai/
                askAi: {
                    assistantId: process.env.ALGOLIA_ASKAI_ASSISTANT_ID || 'xzgtsIXZSf7V',
                    appId: process.env.ALGOLIA_APP_ID || '32YOERUX83',
                    apiKey: process.env.ALGOLIA_SEARCH_API_KEY || '557985309adf0e4df9dcf3cb29c61928',
                    indexName: process.env.ALGOLIA_INDEX_NAME || 'atmos.tools',
                }
            },
            zoom: {
                selector: '.markdown :not(em) > img',
                config: {
                    // options you can specify via https://github.com/francoischalifour/medium-zoom#usage
                    background: {
                        light: 'rgb(255, 255, 255)',
                        dark: 'rgb(50, 50, 50)'
                    }
                }
            },
            colorMode: {
                // "light" | "dark"
                defaultMode: 'dark',

                // Hides the switch in the navbar
                // Useful if you want to force a specific mode
                disableSwitch: false,

                // Should respect the user's color scheme preference
                // "light" | "dark" | "system"
                respectPrefersColorScheme: false,
              },

              mermaid: {
                theme: {
                    light: 'neutral',
                    dark: 'dark',

                },
              },
        }),

    customFields: {
        // Point local/preview builds at the companion newsletter service when needed.
        newsletterEmbedOrigin: process.env.ATMOS_NEWSLETTER_EMBED_ORIGIN || 'https://cloudposse.com',
        latestRelease: 'v0.0.0', // initial placeholder
        buildYear: getBuildDate().getUTCFullYear(),
        // Render downloads from the same revision as the deployed site, including PR casts.
        castGitRef: process.env.GITHUB_SHA || 'main',
        },

    markdown: {
        mermaid: true,
        hooks: {
            onBrokenMarkdownLinks: 'warn',
        },
    },

    themes: ['@docusaurus/theme-mermaid']
};

module.exports = config;
