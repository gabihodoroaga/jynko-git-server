import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { Observable } from 'rxjs';
import {
  UserMe,
  LogoutResponse,
  AppVersionInfo,
  Repository,
  BranchItem,
  TagItem,
  CommitDetailsResponse,
  TreeResponse,
  BlobResponse,
  CommitInfo,
  CompareResponse,
  PullRequest,
  PRDetailsResponse,
  PRComment,
  SettingsBundleResponse,
  Collaborator,
  BranchProtection,
  SetBranchProtectedResponse,
  HooksConfig,
  Webhook,
  CSRRepoInfo,
  BuildRun
} from '../models/api.models';

@Injectable({
  providedIn: 'root'
})
export class ApiService {
  private readonly http = inject(HttpClient);
  private readonly baseUrl = '/api/v1';

  getMe(): Observable<UserMe> {
    return this.http.get<UserMe>(`${this.baseUrl}/me`, {
      headers: { 'Cache-Control': 'no-cache' }
    });
  }

  /** GITS-32: set the signed-in user's display name (shown as "Name <email>"). */
  updateMyProfile(name: string): Observable<{ email: string; name: string }> {
    return this.http.put<{ email: string; name: string }>(`${this.baseUrl}/me/profile`, { name });
  }

  logout(): Observable<LogoutResponse> {
    return this.http.post<LogoutResponse>(`${this.baseUrl}/auth/logout`, {});
  }

  getVersion(): Observable<AppVersionInfo> {
    return this.http.get<AppVersionInfo>(`${this.baseUrl}/version`, {
      headers: { 'Cache-Control': 'no-cache' }
    });
  }

  listRepos(visibility?: string): Observable<{ repositories: Repository[] }> {
    let params = new HttpParams();
    if (visibility) {
      params = params.set('visibility', visibility);
    }
    return this.http.get<{ repositories: Repository[] }>(`${this.baseUrl}/repos`, { params });
  }

  createRepo(payload: {
    owner: string;
    name: string;
    description: string;
    visibility: string;
  }): Observable<Repository> {
    return this.http.post<Repository>(`${this.baseUrl}/repos`, payload);
  }

  getRepo(owner: string, repo: string): Observable<{
    repository: Repository;
    role: string;
    branches: BranchItem[];
    tags?: TagItem[];
  }> {
    return this.http.get<{
      repository: Repository;
      role: string;
      branches: BranchItem[];
      tags?: TagItem[];
    }>(`${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`);
  }

  updateRepo(owner: string, repo: string, payload: Partial<Repository>): Observable<Repository> {
    return this.http.patch<Repository>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`,
      payload
    );
  }

  listBranches(owner: string, repo: string): Observable<{ branches: BranchItem[]; tags?: TagItem[] }> {
    return this.http.get<{ branches: BranchItem[]; tags?: TagItem[] }>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/branches`
    );
  }

  getTree(owner: string, repo: string, ref: string, path: string): Observable<TreeResponse> {
    let params = new HttpParams();
    if (ref) {
      params = params.set('ref', ref);
    }
    if (path) {
      params = params.set('path', path);
    }
    return this.http.get<TreeResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/tree`,
      { params }
    );
  }

  /** GITS-34: a single commit with its parents and diff. */
  getCommit(owner: string, repo: string, sha: string): Observable<CommitDetailsResponse> {
    return this.http.get<CommitDetailsResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/commits/${encodeURIComponent(sha)}`
    );
  }

  getBlob(owner: string, repo: string, ref: string, path: string): Observable<BlobResponse> {
    let params = new HttpParams().set('path', path);
    if (ref) {
      params = params.set('ref', ref);
    }
    return this.http.get<BlobResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/blob`,
      { params }
    );
  }

  getCommits(owner: string, repo: string, ref: string, limit = 50): Observable<{ ref: string; commits: CommitInfo[] }> {
    let params = new HttpParams().set('limit', limit.toString());
    if (ref) {
      params = params.set('ref', ref);
    }
    return this.http.get<{ ref: string; commits: CommitInfo[] }>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/commits`,
      { params }
    );
  }

  compareBranches(owner: string, repo: string, base: string, head: string): Observable<CompareResponse> {
    let params = new HttpParams();
    if (base) {
      params = params.set('base', base);
    }
    if (head) {
      params = params.set('head', head);
    }
    return this.http.get<CompareResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/compare`,
      { params }
    );
  }

  listPulls(owner: string, repo: string, status: string): Observable<{ pullRequests: PullRequest[] }> {
    const params = new HttpParams().set('status', status);
    return this.http.get<{ pullRequests: PullRequest[] }>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls`,
      { params }
    );
  }

  createPull(owner: string, repo: string, payload: {
    title: string;
    description: string;
    sourceBranch: string;
    targetBranch: string;
  }): Observable<PullRequest> {
    return this.http.post<PullRequest>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls`,
      payload
    );
  }

  getPull(owner: string, repo: string, number: number): Observable<PRDetailsResponse> {
    return this.http.get<PRDetailsResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls/${number}`
    );
  }

  addPullComment(owner: string, repo: string, number: number, payload: {
    body: string;
    filePath?: string;
    line?: number;
    side?: string;
  }): Observable<PRComment> {
    return this.http.post<PRComment>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls/${number}/comments`,
      payload
    );
  }

  submitPullReview(owner: string, repo: string, number: number, payload: {
    state: 'APPROVED' | 'CHANGES_REQUESTED' | 'COMMENTED';
    body: string;
  }): Observable<PullRequest> {
    return this.http.post<PullRequest>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls/${number}/reviews`,
      payload
    );
  }

  mergePull(owner: string, repo: string, number: number, payload: {
    strategy: string;
    deleteSourceBranch: boolean;
  }): Observable<PullRequest> {
    return this.http.post<PullRequest>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls/${number}/merge`,
      payload
    );
  }

  closePull(owner: string, repo: string, number: number): Observable<PullRequest> {
    return this.http.post<PullRequest>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/pulls/${number}/close`,
      {}
    );
  }

  getSettingsBundle(owner: string, repo: string): Observable<SettingsBundleResponse> {
    return this.http.get<SettingsBundleResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/settings`
    );
  }

  upsertCollaborator(owner: string, repo: string, payload: { email: string; role: string }): Observable<Collaborator> {
    return this.http.put<Collaborator>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/collaborators`,
      payload
    );
  }

  removeCollaborator(owner: string, repo: string, email: string): Observable<void> {
    return this.http.delete<void>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/collaborators/${encodeURIComponent(email)}`
    );
  }

  upsertProtection(owner: string, repo: string, payload: Partial<BranchProtection>): Observable<BranchProtection> {
    return this.http.put<BranchProtection>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/protections`,
      payload
    );
  }

  /** Marks a single branch as protected (blocks force-push & deletion) or unprotected (GITS-8). */
  setBranchProtected(owner: string, repo: string, branch: string, isProtected: boolean): Observable<SetBranchProtectedResponse> {
    return this.http.put<SetBranchProtectedResponse>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/branches/protection`,
      { branch, protected: isProtected }
    );
  }

  deleteProtection(owner: string, repo: string, id: string): Observable<void> {
    return this.http.delete<void>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/protections/${encodeURIComponent(id)}`
    );
  }

  saveHooks(owner: string, repo: string, payload: HooksConfig): Observable<HooksConfig> {
    return this.http.put<HooksConfig>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/hooks`,
      payload
    );
  }

  createWebhook(owner: string, repo: string, payload: {
    targetUrl: string;
    secret: string;
    events: string[];
  }): Observable<Webhook> {
    return this.http.post<Webhook>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/webhooks`,
      payload
    );
  }

  deleteWebhook(owner: string, repo: string, id: string): Observable<void> {
    return this.http.delete<void>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/webhooks/${encodeURIComponent(id)}`
    );
  }

  listCSRRepos(project: string): Observable<{ project: string; repositories: CSRRepoInfo[] }> {
    const params = new HttpParams().set('project', project);
    return this.http.get<{ project: string; repositories: CSRRepoInfo[] }>(
      `${this.baseUrl}/csr/repos`,
      { params }
    );
  }

  importCSRRepo(payload: {
    gcpProject: string;
    csrRepoName: string;
    owner: string;
    targetRepoName: string;
    description: string;
    visibility: string;
    enableWriteThroughMirror: boolean;
  }): Observable<Repository> {
    return this.http.post<Repository>(`${this.baseUrl}/csr/import`, payload);
  }

  configureCSRMirror(owner: string, repo: string, payload: {
    csrProject: string;
    csrRepoName: string;
    csrWriteThroughMirror: boolean;
  }): Observable<Repository> {
    return this.http.put<Repository>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/csr`,
      payload
    );
  }

  syncCSRMirrorNow(owner: string, repo: string): Observable<Repository> {
    return this.http.post<Repository>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/csr/sync`,
      {}
    );
  }

  configureCloudBuild(owner: string, repo: string, payload: {
    cloudBuildEnabled: boolean;
    cloudBuildRegion: string;
    cloudBuildBranchRegex: string;
    cloudBuildExcludeBranchRegex: string;
    cloudBuildTagRegex: string;
    cloudBuildIncludedPaths: string[];
    cloudBuildIgnoredPaths: string[];
    cloudBuildConfigPath: string;
    cloudBuildServiceAccount: string;
  }): Observable<Repository> {
    return this.http.put<Repository>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/cloudbuild`,
      payload
    );
  }

  triggerCloudBuild(owner: string, repo: string, branch = ''): Observable<{ buildId: string }> {
    return this.http.post<{ buildId: string }>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/cloudbuild/trigger`,
      { branch }
    );
  }

  listBuilds(owner: string, repo: string, branch = '', sha = ''): Observable<{ builds: BuildRun[] }> {
    let params = new HttpParams();
    if (branch) params = params.set('branch', branch);
    if (sha) params = params.set('sha', sha);
    return this.http.get<{ builds: BuildRun[] }>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/builds`,
      { params }
    );
  }

  getCommitBuildStatus(owner: string, repo: string, sha: string): Observable<{ sha: string; status: string; latest?: BuildRun; builds: BuildRun[] }> {
    return this.http.get<{ sha: string; status: string; latest?: BuildRun; builds: BuildRun[] }>(
      `${this.baseUrl}/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/commits/${encodeURIComponent(sha)}/status`
    );
  }
}
