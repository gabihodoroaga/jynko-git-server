export type AuthMode = 'iap' | 'oidc' | 'dev';

export interface UserMe {
  email: string;
  /** GITS-32: profile display name ("" when not set). */
  name?: string;
  defaultOwner: string;
  authMode?: AuthMode;
  allowDevAuth?: boolean;
  defaultDevEmail?: string;
}

export interface LogoutResponse {
  status: string;
  iapClearCookieUrl: string;
}

export interface AppVersionInfo {
  version: string;
  commit: string;
  buildTime?: string;
  buildId: string;
}

export interface Repository {
  id: string;
  owner: string;
  ownerEmail: string;
  name: string;
  description: string;
  visibility: 'private' | 'internal';
  defaultBranch: string;
  generation: number;
  packs: string[] | null;
  allowMergeCommit: boolean;
  allowSquashMerge: boolean;
  defaultMergeStrategy: 'merge' | 'squash';
  autoDeleteSourceBranch: boolean;
  csrProject?: string;
  csrRepoName?: string;
  csrWriteThroughMirror: boolean;
  csrLastSyncedAt?: string;
  csrLastSyncStatus?: string;
  cloudBuildEnabled?: boolean;
  cloudBuildRegion?: string;
  cloudBuildBranchRegex?: string;
  cloudBuildExcludeBranchRegex?: string;
  cloudBuildTagRegex?: string;
  cloudBuildIncludedPaths?: string[];
  cloudBuildIgnoredPaths?: string[];
  cloudBuildConfigPath?: string;
  cloudBuildServiceAccount?: string;
  cloudBuildLastTriggeredAt?: string;
  cloudBuildLastBuildId?: string;
  cloudBuildLastStatus?: string;
  createdAt: string;
  updatedAt: string;
}

export interface BranchItem {
  name: string;
  refName: string;
  sha: string;
  isDefault: boolean;
  isProtected?: boolean;
}

/** GITS-34: Git tag (`refName` is `refs/tags/<name>`, usable as `ref` for tree/blob/commits). */
export interface TagItem {
  name: string;
  refName: string;
  sha: string;
}

export interface TreeEntry {
  mode: string;
  type: 'blob' | 'tree';
  sha: string;
  size: number;
  name: string;
  path: string;
}

export interface CommitInfo {
  sha: string;
  shortSha: string;
  authorName: string;
  authorEmail: string;
  subject: string;
  body: string;
  committedAt: string;
}

export interface TreeResponse {
  ref: string;
  path: string;
  branches: BranchItem[];
  /** GITS-34: repository tags for the ref picker. */
  tags?: TagItem[];
  entries: TreeEntry[];
  latestCommit?: CommitInfo;
  readmeContent?: string;
  /** Repository path of the README that `readmeContent` was read from (e.g. `README.md`). */
  readmePath?: string;
}

export interface BlobLine {
  number: number;
  text: string;
}

export interface BlobResponse {
  ref: string;
  path: string;
  size: number;
  content: string;
  lines: BlobLine[] | null;
}

export interface PRComment {
  id: string;
  authorEmail: string;
  /** GITS-32: display attribution (see PullRequest.authorName). */
  authorName?: string;
  onBehalfOfEmail?: string;
  body: string;
  commitSha?: string;
  filePath?: string;
  line?: number;
  side?: 'LEFT' | 'RIGHT';
  createdAt: string;
}

export interface PRReview {
  reviewerEmail: string;
  /** GITS-32: display attribution (see PullRequest.authorName). */
  reviewerName?: string;
  onBehalfOfEmail?: string;
  state: 'APPROVED' | 'CHANGES_REQUESTED' | 'COMMENTED';
  commitSha: string;
  body: string;
  updatedAt: string;
}

export interface DiffLine {
  type: 'context' | 'add' | 'del';
  prefix: string;
  content: string;
  oldLine?: number;
  newLine?: number;
  side: 'LEFT' | 'RIGHT';
  anchorId: string;
  comments?: PRComment[];
}

export interface DiffHunk {
  header: string;
  oldStart: number;
  oldLines: number;
  newStart: number;
  newLines: number;
  lines: DiffLine[];
}

export interface FileDiff {
  oldPath: string;
  newPath: string;
  displayPath: string;
  isNew: boolean;
  isDeleted: boolean;
  isRenamed: boolean;
  isBinary: boolean;
  additions: number;
  deletions: number;
  hunks: DiffHunk[];
}

export interface DiffResult {
  files: FileDiff[];
  totalFiles: number;
  totalAdditions: number;
  totalDeletions: number;
  raw: string;
}

/** GITS-34: one commit with its parents and the diff it introduced (vs. first parent). */
export interface CommitDetailsResponse {
  commit: CommitInfo;
  parents: string[];
  diff: DiffResult;
}

export interface CompareResponse {
  base: string;
  head: string;
  branches: BranchItem[];
  commits: CommitInfo[];
  diff: DiffResult;
}

export interface PullRequest {
  number: number;
  title: string;
  description: string;
  authorEmail: string;
  /**
   * GITS-32: display name of the person the PR is attributed to (`onBehalfOfEmail` when set, else
   * `authorEmail`). `onBehalfOfEmail` is set when a trusted agent account opened the PR for that person.
   */
  authorName?: string;
  onBehalfOfEmail?: string;
  sourceBranch: string;
  targetBranch: string;
  headSha: string;
  baseSha: string;
  status: 'open' | 'merged' | 'closed';
  hasConflicts: boolean;
  approvalCount: number;
  requiredCodeOwnerGroups: string[];
  mergedByEmail?: string;
  mergedByName?: string;
  mergedOnBehalfOfEmail?: string;
  mergeCommitSha?: string;
  createdAt: string;
  updatedAt: string;
}

export interface CodeOwnerGroupStatus {
  pattern: string;
  owners: string[];
  files: string[];
  approvedBy?: string;
  satisfied: boolean;
}

export interface CodeOwnersEvaluation {
  foundFile: boolean;
  groups?: CodeOwnerGroupStatus[] | null;
  allSatisfied: boolean;
}

export interface MergeReadiness {
  hasConflicts: boolean;
  conflictFiles?: string[] | null;
  changesRequestedBy?: string[] | null;
  requiredApprovals: number;
  currentApprovals: number;
  approvalsSatisfied: boolean;
  requireCodeOwners: boolean;
  codeOwnersEval: CodeOwnersEvaluation;
  codeOwnersSatisfied: boolean;
  requirePassingBuild?: boolean;
  buildStatus?: string;
  buildLogUrl?: string;
  buildSatisfied?: boolean;
  canMerge: boolean;
  blockedReasons?: string[] | null;
}

export interface BuildRun {
  id: string;
  repoId: string;
  commitSha: string;
  branch: string;
  pusherEmail: string;
  region: string;
  status: 'QUEUED' | 'WORKING' | 'SUCCESS' | 'FAILURE' | 'INTERNAL_ERROR' | 'TIMEOUT' | 'CANCELLED' | string;
  logUrl?: string;
  createdAt: string;
  updatedAt: string;
  finishedAt?: string;
}

export interface PRDetailsResponse {
  pullRequest: PullRequest;
  repository: Repository;
  commits: CommitInfo[] | null;
  diff: DiffResult;
  reviews?: PRReview[] | null;
  allComments?: PRComment[] | null;
  generalComments?: PRComment[] | null;
  readiness: MergeReadiness;
  /** GITS-26: conflicted files with their conflict regions (empty when the PR merges cleanly). */
  conflicts?: ConflictFile[] | null;
}

/** GITS-26: one line of a conflicted file. */
export type ConflictLineKind = 'context' | 'marker' | 'target' | 'base' | 'source';
export type ConflictMarkerRole = 'start' | 'base' | 'separator' | 'end';

export interface ConflictLine {
  number: number;
  kind: ConflictLineKind;
  marker?: ConflictMarkerRole;
  text: string;
}

export interface ConflictHunk {
  startLine: number;
  endLine: number;
  lines: ConflictLine[];
}

export interface ConflictFile {
  path: string;
  /** "Both modified", "Both added", "Deleted in source", "Deleted in target" or "Conflict". */
  status: string;
  /** git conflict types, e.g. "contents", "modify/delete", "add/add", "binary". */
  types: string[];
  messages: string[];
  inBase: boolean;
  inTarget: boolean;
  inSource: boolean;
  isBinary: boolean;
  truncated: boolean;
  conflictCount: number;
  hunks: ConflictHunk[];
}

export interface Collaborator {
  email: string;
  role: 'admin' | 'write' | 'read';
  addedAt: string;
}

export interface BranchProtection {
  id: string;
  pattern: string;
  blockDirectPush: boolean;
  blockForcePush: boolean;
  blockDeletion: boolean;
  requiredApprovals: number;
  requireCodeOwners: boolean;
  dismissStaleReviews: boolean;
  requirePassingBuild?: boolean;
}

export interface SetBranchProtectedResponse {
  branch: string;
  isProtected: boolean;
  protection?: BranchProtection;
  matchedPatterns?: string[];
}

export interface HooksConfig {
  commitMsgRegex: string;
  maxFileSizeBytes: number;
  branchNameRegex: string;
  enableSecretScan: boolean;
  syncPreReceiveUrl: string;
  syncPreReceiveSecret: string;
}

export interface Webhook {
  id: string;
  targetUrl: string;
  secret: string;
  events: string[];
  active: boolean;
  lastDeliveryAt?: string;
  lastStatusCode?: number;
}

export interface SettingsBundleResponse {
  repository: Repository;
  collaborators: Collaborator[];
  branchProtections: BranchProtection[];
  hooksConfig: HooksConfig;
  webhooks: Webhook[];
}

export interface CSRRepoInfo {
  fullName: string;
  gcpProject: string;
  name: string;
  url: string;
  sizeBytes: number;
  alreadyImported: boolean;
  importedRepoId?: string;
  csrWriteThroughMirror: boolean;
}
