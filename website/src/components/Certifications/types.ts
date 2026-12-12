/** Data shapes produced by website/plugins/certifications/content.js. */

export interface Question {
  id: number;
  question: string;
  options: string[];
  correctAnswers: string[];
  multiSelect: boolean;
  explanation: string;
  source: string;
  domain: string | number;
  objective: string;
  fixture?: string;
}

export interface Objective {
  id: string;
  text: string;
  docs: string[];
}

export interface Domain {
  id: string | number;
  name: string;
  weight: number;
  objectives?: Objective[];
}

export interface ExamFacts {
  questions: number;
  minutes: number;
  passMark: number;
  practiceExams: number;
  supplementary: number;
}

export interface PracticeExam {
  number: number;
  source: string;
  count: number;
}

export interface CertificationSummary {
  slug: string;
  name: string;
  code: string;
  level: string;
  wave: number;
  status: 'draft' | 'beta' | 'live' | 'retired';
  order: number;
  summary: string;
  atmosVersion: string;
  edition: string;
  factsDate: string;
  exam: ExamFacts;
  domains: Domain[];
  questionCount: number;
  path: string;
}

export interface CertificationGuide extends CertificationSummary {
  prerequisites: string[];
  recommended: string[];
  successor: string | null;
  practiceExams: PracticeExam[];
  hasStudyNotes: boolean;
  hasResources: boolean;
}

export interface LandingData {
  routeBasePath: string;
  certifications: CertificationSummary[];
}

export interface PageData {
  page: 'study-notes' | 'resources';
  title: string;
  markdown: string;
}
