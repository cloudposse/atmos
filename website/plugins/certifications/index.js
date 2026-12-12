/**
 * Docusaurus plugin for the Atmos certifications (docs/prd/atmos-certifications.md, section 3).
 *
 * Reads certifications/<slug>/ at build time, validates every bank (the build fails on errors), and adds:
 *   /certifications                         landing page
 *   /certifications/<slug>                  exam guide
 *   /certifications/<slug>/study-notes      study notes
 *   /certifications/<slug>/resources        resource links
 *   /certifications/<slug>/practice         practice mode
 *   /certifications/<slug>/exam/<n>         exam mode for practice exam n
 *
 * Each bank is a separate data module passed only to its own practice and exam routes, so questions never load on
 * other pages. Draft certifications are shown only in development and in builds with
 * ATMOS_SHOW_DRAFT_CERTIFICATIONS=true. With nothing to show, no route is added.
 */
const path = require('path');
const { bankLinks, brokenBankLinks, guideData, loadCertifications, practiceExams, showDrafts, summarize } = require('./content');

const COMPONENTS = '@site/src/components/Certifications';

module.exports = function certificationsPlugin(context, options = {}) {
  const { sourceDir = '../certifications', routeBasePath = '/certifications' } = options;
  const absoluteSourceDir = path.resolve(context.siteDir, sourceDir);

  return {
    name: 'certifications',

    async loadContent() {
      const includeDrafts = showDrafts();
      const { certifications, errors, warnings } = loadCertifications(absoluteSourceDir, { includeDrafts });
      for (const warning of warnings) console.warn(`[certifications] ${warning}`);
      if (errors.length) {
        throw new Error(`[certifications] ${errors.length} error(s):\n  ${errors.join('\n  ')}`);
      }
      console.log(`[certifications] Loaded ${certifications.length} certification(s) (drafts ${includeDrafts ? 'shown' : 'hidden'})`);
      return { certifications };
    },

    async contentLoaded({ content, actions }) {
      const { createData, addRoute, setGlobalData } = actions;
      const { certifications } = content;
      const summaries = certifications.map((cert) => summarize(cert, routeBasePath));
      setGlobalData({ routeBasePath, certifications: summaries });
      if (certifications.length === 0) return;

      const landingData = await createData('certifications-landing.json', JSON.stringify({ routeBasePath, certifications: summaries }));
      addRoute({ path: routeBasePath, component: `${COMPONENTS}/LandingPage.tsx`, modules: { landingData }, exact: true });

      for (const cert of certifications) {
        const { slug } = cert.meta;
        const base = `${routeBasePath}/${slug}`;
        const certData = await createData(`certification-${slug}.json`, JSON.stringify(guideData(cert, routeBasePath)));
        addRoute({ path: base, component: `${COMPONENTS}/GuidePage.tsx`, modules: { certData }, exact: true });

        for (const [page, title, markdown] of [
          ['study-notes', 'Study Notes', cert.studyNotes],
          ['resources', 'Resources', cert.resources],
        ]) {
          if (!markdown) continue;
          const pageData = await createData(`certification-${slug}-${page}.json`, JSON.stringify({ page, title, markdown }));
          addRoute({ path: `${base}/${page}`, component: `${COMPONENTS}/MarkdownPage.tsx`, modules: { certData, pageData }, exact: true });
        }

        if (cert.bank.length === 0) continue;
        const bankData = await createData(`certification-${slug}-bank.json`, JSON.stringify(cert.bank));
        addRoute({ path: `${base}/practice`, component: `${COMPONENTS}/PracticePage.tsx`, modules: { certData, bankData }, exact: true });
        for (const exam of practiceExams(cert.meta, cert.bank)) {
          const examData = await createData(`certification-${slug}-exam-${exam.number}.json`, JSON.stringify(exam));
          addRoute({
            path: `${base}/exam/${exam.number}`,
            component: `${COMPONENTS}/ExamPage.tsx`,
            modules: { certData, bankData, examData },
            exact: true,
          });
        }
      }
    },

    // Questions render only in the browser, so check their internal links against the built routes here.
    async postBuild({ content, routesPaths }) {
      const broken = [];
      for (const cert of content.certifications) {
        for (const link of brokenBankLinks(bankLinks(cert.bank), routesPaths)) {
          broken.push(`${cert.meta.slug} question ${link.id}: ${link.route}`);
        }
      }
      if (broken.length) {
        throw new Error(`[certifications] ${broken.length} broken link(s) in question banks:\n  ${broken.join('\n  ')}`);
      }
    },

    getPathsToWatch() {
      return [path.join(absoluteSourceDir, '**', '*.{yaml,json,md}')];
    },
  };
};
