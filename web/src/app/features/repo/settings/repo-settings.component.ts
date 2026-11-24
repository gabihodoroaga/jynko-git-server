import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute } from '@angular/router';
import { ApiService } from '../../../core/services/api.service';
import { RepoContextService } from '../../../core/services/repo-context.service';
import {
  BranchItem,
  BranchProtection,
  Collaborator,
  HooksConfig,
  Repository,
  Webhook
} from '../../../core/models/api.models';
import {
  BranchSelectComponent,
  sortBranchesDefaultFirst
} from '../../../shared/components/branch-select.component';

@Component({
  selector: 'app-repo-settings',
  standalone: true,
  imports: [CommonModule, FormsModule, BranchSelectComponent],
  template: `
    @if (statusBanner()) {
      <div class="mb-4 p-3 rounded-xl bg-emerald-50 border border-emerald-200 text-xs text-emerald-800 font-medium">
        {{ statusBanner() }}
      </div>
    }
    @if (errorBanner()) {
      <div class="mb-4 p-3 rounded-xl bg-rose-50 border border-rose-200 text-xs text-rose-700 font-medium">
        {{ errorBanner() }}
      </div>
    }

    @if (repo(); as r) {
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <!-- 1. General & Merge Strategy Settings -->
        <div class="bg-white border border-slate-200 rounded-xl p-5 shadow-xs space-y-4">
          <h2 class="text-sm font-semibold text-slate-900">1. General &amp; Merge Options</h2>
          <form (ngSubmit)="saveGeneral()" class="space-y-3 text-xs">
            <div>
              <label for="settings-desc" class="block font-medium text-slate-700 mb-1">Description</label>
              <input id="settings-desc" type="text" name="desc" [(ngModel)]="r.description"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600" />
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <div>
                <label id="settings-default-branch-label" for="settings-default-branch" class="block font-medium text-slate-700 mb-1">Default Branch</label>
                <app-branch-select
                  buttonId="settings-default-branch"
                  ariaLabelledBy="settings-default-branch-label"
                  headerLabel="Select default branch"
                  valueMode="refName"
                  [fullWidth]="true"
                  [branches]="defaultBranchOptions(r)"
                  [value]="r.defaultBranch"
                  (valueChange)="r.defaultBranch = $event">
                </app-branch-select>
              </div>
              <div>
                <label for="settings-vis" class="block font-medium text-slate-700 mb-1">Visibility</label>
                <select id="settings-vis" name="vis" [(ngModel)]="r.visibility"
                        class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600">
                  <option value="private">Private</option>
                  <option value="internal">Internal</option>
                </select>
              </div>
              <div>
                <label for="settings-strategy" class="block font-medium text-slate-700 mb-1">Default Merge Strategy</label>
                <select id="settings-strategy" name="strategy" [(ngModel)]="r.defaultMergeStrategy"
                        class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600">
                  <option value="merge">Merge Commit (--no-ff)</option>
                  <option value="squash">Squash Merge</option>
                </select>
              </div>
            </div>
            <div class="space-y-1.5 pt-1">
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="allowMerge" [(ngModel)]="r.allowMergeCommit" />
                <span>Allow Merge Commits (<code class="code-font">--no-ff</code>)</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="allowSquash" [(ngModel)]="r.allowSquashMerge" />
                <span>Allow Squash Merges</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="autoDel" [(ngModel)]="r.autoDeleteSourceBranch" />
                <span>Automatically delete source branch after Pull Request merge</span>
              </label>
            </div>
            <button type="submit"
                    class="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold transition cursor-pointer">
              Save General Settings
            </button>
          </form>
        </div>

        <!-- 2. Collaborators & Fine-Grained RBAC -->
        <div class="bg-white border border-slate-200 rounded-xl p-4 sm:p-5 shadow-xs space-y-4">
          <h2 class="text-sm font-semibold text-slate-900">2. Collaborators &amp; IAP RBAC</h2>
          <form (ngSubmit)="addCollaborator()" class="flex flex-col sm:flex-row items-stretch sm:items-center gap-2 text-xs">
            <input type="email" name="collabEmail" [(ngModel)]="newCollabEmail" required placeholder="engineer@company.com"
                   class="w-full sm:flex-1 px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
            <select name="collabRole" [(ngModel)]="newCollabRole"
                    class="w-full sm:w-auto px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900">
              <option value="read">read</option>
              <option value="write">write</option>
              <option value="admin">admin</option>
            </select>
            <button type="submit"
                    class="w-full sm:w-auto px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer">
              Grant
            </button>
          </form>

          <div class="divide-y divide-slate-200 border border-slate-200 rounded-lg">
            @for (c of collaborators(); track c.email) {
              <div class="px-3 py-2 flex items-center justify-between text-xs">
                <div class="truncate max-w-[200px] xs:max-w-xs">
                  <span class="font-medium text-slate-900">{{ c.email }}</span>
                  <span class="ml-2 px-2 py-0.5 rounded-full bg-slate-100 text-slate-700 border border-slate-200 text-[11px]">{{ c.role }}</span>
                </div>
                <button type="button" (click)="removeCollaborator(c.email)"
                        class="text-rose-600 hover:underline cursor-pointer text-xs shrink-0 ml-2">Remove</button>
              </div>
            } @empty {
              <div class="p-3 text-xs text-slate-500 text-center">No additional collaborators configured.</div>
            }
          </div>
        </div>

        <!-- 3. Protected Branches & CODEOWNERS -->
        <div class="bg-white border border-slate-200 rounded-xl p-4 sm:p-5 shadow-xs space-y-4">
          <h2 class="text-sm font-semibold text-slate-900">3. Protected Branches &amp; CODEOWNERS</h2>

          <!-- Per-branch quick toggle (GITS-8): protected = no force-push, no deletion -->
          <div class="space-y-2">
            <p class="text-xs text-slate-600">
              Protected branches cannot be force-pushed or deleted. Toggle any branch below, or use the rule form for patterns
              (e.g. <code class="code-font">release/*</code>) and review requirements.
            </p>
            <div class="divide-y divide-slate-200 border border-slate-200 rounded-lg">
              @for (b of branchList(); track b.refName) {
                <div class="px-3 py-2 flex items-center justify-between text-xs gap-2">
                  <div class="flex items-center gap-2 min-w-0">
                    <code class="code-font font-semibold text-slate-900 truncate">{{ b.name }}</code>
                    @if (b.isDefault) {
                      <span class="px-1.5 text-[10px] rounded-full bg-sky-50 text-sky-700 border border-sky-200 font-semibold shrink-0">default</span>
                    }
                    @if (b.isProtected) {
                      <span class="px-1.5 text-[10px] rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-semibold shrink-0">protected</span>
                    }
                  </div>
                  <label class="flex items-center gap-2 shrink-0 cursor-pointer">
                    <span class="text-slate-600">{{ b.isProtected ? 'Protected' : 'Unprotected' }}</span>
                    <input type="checkbox" [attr.aria-label]="'Protect branch ' + b.name"
                           [checked]="!!b.isProtected" [disabled]="togglingBranch() === b.name"
                           (change)="toggleBranchProtected(b, $any($event.target))" />
                  </label>
                </div>
              } @empty {
                <div class="p-3 text-xs text-slate-500 text-center">No branches yet. Push a branch to protect it.</div>
              }
            </div>
          </div>

          <h3 class="text-xs font-semibold text-slate-800 pt-2">Advanced protection rules</h3>
          <form (ngSubmit)="saveProtection()" class="space-y-3 text-xs">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label class="block font-medium text-slate-700 mb-1">Branch Pattern</label>
                <input type="text" name="pattern" [(ngModel)]="protForm.pattern" required placeholder="main or release/*"
                       class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 code-font" />
              </div>
              <div>
                <label class="block font-medium text-slate-700 mb-1">Required Approvals</label>
                <input type="number" name="approvals" [(ngModel)]="protForm.requiredApprovals" min="0" max="10"
                       class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
              </div>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="blockDirect" [(ngModel)]="protForm.blockDirectPush" />
                <span>Block direct pushes</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="blockForce" [(ngModel)]="protForm.blockForcePush" />
                <span>Block force pushes</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="blockDeletion" [(ngModel)]="protForm.blockDeletion" />
                <span>Block deletion</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="codeowners" [(ngModel)]="protForm.requireCodeOwners" />
                <span>Require CODEOWNERS</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="dismissStale" [(ngModel)]="protForm.dismissStaleReviews" />
                <span>Dismiss stale approvals</span>
              </label>
            </div>
            <div class="flex items-center gap-3">
              <button type="submit"
                      class="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer">
                {{ editingProtection() ? 'Save Rule Changes' : 'Upsert Branch Protection' }}
              </button>
              @if (editingProtection(); as editing) {
                <span class="text-slate-500">Editing <code class="code-font">{{ editing.pattern }}</code></span>
                <button type="button" (click)="cancelEditProtection()"
                        class="text-slate-600 hover:underline cursor-pointer">Cancel</button>
              }
            </div>
          </form>

          <div class="divide-y divide-slate-200 border border-slate-200 rounded-lg">
            @for (bp of protections(); track bp.id) {
              <div class="px-3 py-2 flex items-center justify-between text-xs">
                <div>
                  <code class="code-font font-semibold text-slate-900">{{ bp.pattern }}</code>
                  <span class="text-slate-500 ml-2">
                    {{ bp.requiredApprovals }} approval(s)
                    {{ bp.requireCodeOwners ? '• CODEOWNERS' : '' }}
                    {{ bp.blockDirectPush ? '• No direct push' : '' }}
                    {{ bp.blockForcePush ? '• No force push' : '' }}
                    {{ bp.blockDeletion ? '• No deletion' : '' }}
                  </span>
                </div>
                <div class="flex items-center gap-3 shrink-0">
                  <button type="button" (click)="editProtection(bp)"
                          class="text-sky-700 hover:underline cursor-pointer">Edit</button>
                  <button type="button" (click)="deleteProtection(bp.id)"
                          class="text-rose-600 hover:underline cursor-pointer">Delete</button>
                </div>
              </div>
            }
          </div>
        </div>

        <!-- 4. Built-in Pre-Receive Policy Hooks -->
        <div class="bg-white border border-slate-200 rounded-xl p-4 sm:p-5 shadow-xs space-y-4">
          <h2 class="text-sm font-semibold text-slate-900">4. Pre-Receive Policy Hooks</h2>
          <form (ngSubmit)="saveHooks()" class="space-y-3 text-xs">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label class="block font-medium text-slate-700 mb-1">Commit Message Regex</label>
                <input type="text" name="commitRegex" [(ngModel)]="hooks().commitMsgRegex" placeholder="^(feat|fix|chore):"
                       class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 code-font" />
              </div>
              <div>
                <label class="block font-medium text-slate-700 mb-1">Branch Name Regex</label>
                <input type="text" name="branchRegex" [(ngModel)]="hooks().branchNameRegex" placeholder="^(main|feature/.*)$"
                       class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 code-font" />
              </div>
            </div>
            <div>
              <label class="block font-medium text-slate-700 mb-1">Max Blob File Size (Bytes, 0 = unlimited)</label>
              <input type="number" name="maxBytes" [(ngModel)]="hooks().maxFileSizeBytes"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
            </div>
            <label class="flex items-center space-x-2">
              <input type="checkbox" name="secretScan" [(ngModel)]="hooks().enableSecretScan" />
              <span>Block pushes containing GCP service account keys, AWS keys, private keys, or tokens</span>
            </label>
            <button type="submit"
                    class="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer">
              Save Pre-Receive Policy
            </button>
          </form>
        </div>

        <!-- 5. Outbound Async Webhooks -->
        <div class="bg-white border border-slate-200 rounded-xl p-4 sm:p-5 shadow-xs space-y-4">
          <h2 class="text-sm font-semibold text-slate-900">5. Outbound Webhooks (HMAC-SHA256)</h2>
          <form (ngSubmit)="createWebhook()" class="space-y-2.5 text-xs">
            <input type="url" name="whUrl" [(ngModel)]="newWebhookUrl" required placeholder="https://ci.example.com/webhook"
                   class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
            <div class="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
              <input type="text" name="whSecret" [(ngModel)]="newWebhookSecret" placeholder="HMAC Secret"
                     class="flex-1 px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
              <button type="submit"
                      class="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer">
                Add Webhook
              </button>
            </div>
          </form>
          <div class="divide-y divide-slate-200 border border-slate-200 rounded-lg">
            @for (wh of webhooks(); track wh.id) {
              <div class="px-3 py-2 flex items-center justify-between text-xs">
                <span class="code-font truncate max-w-xs">{{ wh.targetUrl }}</span>
                <button type="button" (click)="deleteWebhook(wh.id)"
                        class="text-rose-600 hover:underline cursor-pointer">Delete</button>
              </div>
            }
          </div>
        </div>

        <!-- 6. CSR Pattern A Write-Through Mirror -->
        <div class="bg-white border border-slate-200 rounded-xl p-5 shadow-xs space-y-4">
          <div class="flex items-center justify-between">
            <h2 class="text-sm font-semibold text-slate-900">6. CSR Write-Through Mirror</h2>
            @if (r.csrLastSyncStatus) {
              <span class="px-2 py-0.5 text-[11px] rounded-full bg-amber-50 text-amber-800 border border-amber-200">
                Status: {{ r.csrLastSyncStatus }}
              </span>
            }
          </div>
          <form (ngSubmit)="saveCSRMirror()" class="space-y-3 text-xs">
            <div class="grid grid-cols-2 gap-3">
              <div>
                <label class="block font-medium text-slate-700 mb-1">GCP Project ID</label>
                <input type="text" name="csrProj" [(ngModel)]="r.csrProject" placeholder="my-gcp-project"
                       class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
              </div>
              <div>
                <label class="block font-medium text-slate-700 mb-1">CSR Repo Name</label>
                <input type="text" name="csrRepo" [(ngModel)]="r.csrRepoName" placeholder="my-csr-repo"
                       class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900" />
              </div>
            </div>
            <label class="flex items-center space-x-2">
              <input type="checkbox" name="csrMirror" [(ngModel)]="r.csrWriteThroughMirror" />
              <span>Automatically <code class="code-font">git push --mirror</code> to CSR after every push or PR merge</span>
            </label>
            <div class="flex items-center space-x-2">
              <button type="submit"
                      class="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer">
                Save CSR Mirror Config
              </button>
              @if (r.csrProject && r.csrRepoName) {
                <button type="button" (click)="syncCSRNow()"
                        class="px-3.5 py-2 rounded-lg bg-amber-50 hover:bg-amber-100 text-amber-800 border border-amber-200 font-semibold cursor-pointer">
                  Sync Now
                </button>
              }
            </div>
          </form>
        </div>
      </div>
    }
  `
})
export class RepoSettingsComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(ApiService);
  private readonly ctx = inject(RepoContextService);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  readonly repo = signal<Repository | null>(null);
  readonly collaborators = signal<Collaborator[]>([]);
  readonly protections = signal<BranchProtection[]>([]);
  readonly togglingBranch = signal<string>('');
  /** Existing repository branches with their effective protection status (default branch first). */
  readonly branchList = computed<BranchItem[]>(() => sortBranchesDefaultFirst(this.ctx.branches()));
  readonly hooks = signal<HooksConfig>({
    commitMsgRegex: '',
    maxFileSizeBytes: 0,
    branchNameRegex: '',
    enableSecretScan: false,
    syncPreReceiveUrl: '',
    syncPreReceiveSecret: ''
  });
  readonly webhooks = signal<Webhook[]>([]);

  readonly statusBanner = signal<string>('');
  readonly errorBanner = signal<string>('');

  newCollabEmail = '';
  newCollabRole = 'write';

  protForm: Partial<BranchProtection> = this.defaultProtForm();
  /** The persisted rule currently loaded into `protForm` via "Edit" (null when creating a new rule). */
  readonly editingProtection = signal<BranchProtection | null>(null);

  newWebhookUrl = '';
  newWebhookSecret = '';

  ngOnInit(): void {
    this.route.parent?.paramMap.subscribe((params) => {
      this.owner.set(params.get('owner') || '');
      this.repoName.set(params.get('repo') || '');
      this.loadSettings();
    });
  }

  loadSettings(): void {
    const owner = this.owner();
    const repo = this.repoName();
    if (!owner || !repo) {
      return;
    }
    this.api.getSettingsBundle(owner, repo).subscribe({
      next: (res) => {
        this.repo.set(res.repository);
        const defShort = this.shortBranchName(res.repository?.defaultBranch);
        if (defShort && this.protForm.pattern === 'main') {
          this.protForm.pattern = defShort;
        }
        this.collaborators.set(res.collaborators || []);
        this.protections.set(res.branchProtections || []);
        this.hooks.set(
          res.hooksConfig || {
            commitMsgRegex: '',
            maxFileSizeBytes: 0,
            branchNameRegex: '',
            enableSecretScan: false,
            syncPreReceiveUrl: '',
            syncPreReceiveSecret: ''
          }
        );
        this.webhooks.set(res.webhooks || []);
      },
      error: (err) => this.errorBanner.set(err?.error?.error || 'Admin access required to manage settings')
    });
  }

  private flashStatus(msg: string): void {
    this.errorBanner.set('');
    this.statusBanner.set(msg);
    setTimeout(() => this.statusBanner.set(''), 2500);
  }

  shortBranchName(refName?: string): string {
    const raw = (refName || '').trim();
    if (raw.startsWith('refs/heads/')) {
      return raw.slice('refs/heads/'.length);
    }
    return raw || 'main';
  }

  defaultBranchOptions(r: Repository): BranchItem[] {
    const known = this.ctx.branches();
    const curRef = r.defaultBranch?.startsWith('refs/heads/')
      ? r.defaultBranch
      : `refs/heads/${this.shortBranchName(r.defaultBranch)}`;
    if (known.length === 0) {
      return [{ name: this.shortBranchName(curRef), refName: curRef, sha: '', isDefault: true }];
    }
    if (known.some((b) => b.refName === curRef)) {
      return sortBranchesDefaultFirst(known);
    }
    const hasExistingDefault = known.some((b) => b.isDefault);
    return sortBranchesDefaultFirst([
      { name: this.shortBranchName(curRef), refName: curRef, sha: '', isDefault: !hasExistingDefault },
      ...known
    ]);
  }

  saveGeneral(): void {
    const r = this.repo();
    if (!r) {
      return;
    }
    this.api.updateRepo(this.owner(), this.repoName(), r).subscribe({
      next: (updated) => {
        this.repo.set(updated);
        this.ctx.loadRepository(this.owner(), this.repoName());
        this.flashStatus('General & merge settings saved.');
      },
      error: (err) => this.errorBanner.set(err?.error?.error || 'Failed to save settings')
    });
  }

  addCollaborator(): void {
    if (!this.newCollabEmail.trim()) {
      return;
    }
    this.api
      .upsertCollaborator(this.owner(), this.repoName(), {
        email: this.newCollabEmail.trim(),
        role: this.newCollabRole
      })
      .subscribe({
        next: () => {
          this.newCollabEmail = '';
          this.loadSettings();
          this.flashStatus('Collaborator updated.');
        }
      });
  }

  removeCollaborator(email: string): void {
    this.api.removeCollaborator(this.owner(), this.repoName(), email).subscribe({
      next: () => {
        this.loadSettings();
        this.flashStatus('Collaborator removed.');
      }
    });
  }

  private defaultProtForm(pattern = 'main'): Partial<BranchProtection> {
    return {
      pattern,
      blockDirectPush: false,
      blockForcePush: true,
      blockDeletion: true,
      requiredApprovals: 1,
      requireCodeOwners: true,
      dismissStaleReviews: true
    };
  }

  private normalizePattern(pattern?: string): string {
    const p = (pattern || '').trim();
    return p.startsWith('refs/heads/') ? p.slice('refs/heads/'.length) : p;
  }

  saveProtection(): void {
    const editing = this.editingProtection();
    // Never send a stale `id`: only keep it when saving changes to the rule being edited with the SAME pattern.
    // If the pattern was changed, the rule is replaced: the new pattern is saved as its own rule, then the old one is removed.
    const { id: _ignored, ...rest } = this.protForm;
    const samePattern = !!editing && this.normalizePattern(editing.pattern) === this.normalizePattern(rest.pattern);
    const payload: Partial<BranchProtection> = samePattern && editing ? { ...rest, id: editing.id } : rest;
    const replacedId = editing && !samePattern ? editing.id : '';

    this.api.upsertProtection(this.owner(), this.repoName(), payload).subscribe({
      next: (saved) => {
        const finish = () => {
          this.resetProtForm();
          this.reloadProtectionState();
          this.flashStatus(replacedId ? 'Branch protection rule replaced.' : 'Branch protection rule saved.');
        };
        if (replacedId && saved?.id !== replacedId) {
          this.api.deleteProtection(this.owner(), this.repoName(), replacedId).subscribe({
            next: finish,
            error: (err) => {
              this.resetProtForm();
              this.reloadProtectionState();
              this.errorBanner.set(err?.error?.error || 'New rule saved, but failed to remove the previous rule');
            }
          });
          return;
        }
        finish();
      },
      error: (err) => this.errorBanner.set(err?.error?.error || 'Failed to save branch protection rule')
    });
  }

  cancelEditProtection(): void {
    this.resetProtForm();
  }

  private resetProtForm(): void {
    this.editingProtection.set(null);
    this.protForm = this.defaultProtForm(this.shortBranchName(this.repo()?.defaultBranch));
  }

  deleteProtection(id: string): void {
    this.api.deleteProtection(this.owner(), this.repoName(), id).subscribe({
      next: () => {
        if (this.editingProtection()?.id === id) {
          this.resetProtForm();
        }
        this.reloadProtectionState();
        this.flashStatus('Branch protection rule deleted.');
      }
    });
  }

  editProtection(bp: BranchProtection): void {
    this.editingProtection.set({ ...bp });
    const { id: _ignored, ...rest } = bp;
    this.protForm = { ...rest };
  }

  toggleBranchProtected(branch: BranchItem, checkbox: HTMLInputElement): void {
    const isProtected = checkbox.checked;
    this.togglingBranch.set(branch.name);
    this.api.setBranchProtected(this.owner(), this.repoName(), branch.name, isProtected).subscribe({
      next: () => {
        this.togglingBranch.set('');
        this.reloadProtectionState();
        this.flashStatus(isProtected ? `Branch "${branch.name}" is now protected.` : `Branch "${branch.name}" is no longer protected.`);
      },
      error: (err) => {
        this.togglingBranch.set('');
        // The browser already flipped the checkbox; revert it explicitly because the bound `[checked]`
        // value may not change (e.g. still `true` after a 409), so change detection would not rewrite the DOM.
        checkbox.checked = !!branch.isProtected;
        this.reloadProtectionState();
        this.statusBanner.set('');
        this.errorBanner.set(err?.error?.error || 'Failed to update branch protection');
      }
    });
  }

  /** Refreshes both the rule list and the branch list (which carries the effective `isProtected` flag). */
  private reloadProtectionState(): void {
    this.loadSettings();
    this.ctx.refreshBranches(this.owner(), this.repoName());
  }

  saveHooks(): void {
    this.api.saveHooks(this.owner(), this.repoName(), this.hooks()).subscribe({
      next: () => this.flashStatus('Pre-receive hooks saved.')
    });
  }

  createWebhook(): void {
    if (!this.newWebhookUrl.trim()) {
      return;
    }
    this.api
      .createWebhook(this.owner(), this.repoName(), {
        targetUrl: this.newWebhookUrl.trim(),
        secret: this.newWebhookSecret.trim(),
        events: ['*']
      })
      .subscribe({
        next: () => {
          this.newWebhookUrl = '';
          this.newWebhookSecret = '';
          this.loadSettings();
          this.flashStatus('Webhook created.');
        }
      });
  }

  deleteWebhook(id: string): void {
    this.api.deleteWebhook(this.owner(), this.repoName(), id).subscribe({
      next: () => {
        this.loadSettings();
        this.flashStatus('Webhook deleted.');
      }
    });
  }

  saveCSRMirror(): void {
    const r = this.repo();
    if (!r) {
      return;
    }
    this.api
      .configureCSRMirror(this.owner(), this.repoName(), {
        csrProject: r.csrProject || '',
        csrRepoName: r.csrRepoName || '',
        csrWriteThroughMirror: !!r.csrWriteThroughMirror
      })
      .subscribe({
        next: (updated) => {
          this.repo.set(updated);
          this.ctx.loadRepository(this.owner(), this.repoName());
          this.flashStatus('CSR write-through mirror settings updated.');
        },
        error: (err) => this.errorBanner.set(err?.error?.error || 'Failed to configure CSR mirror')
      });
  }

  syncCSRNow(): void {
    this.api.syncCSRMirrorNow(this.owner(), this.repoName()).subscribe({
      next: (updated) => {
        this.repo.set(updated);
        this.flashStatus('CSR mirror synchronized.');
      },
      error: (err) => this.errorBanner.set(err?.error?.error || 'CSR sync failed')
    });
  }
}
