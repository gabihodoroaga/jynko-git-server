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
import { YokoIconComponent } from '../../../shared/ui/yoko-icon.component';

@Component({
  selector: 'app-repo-settings',
  standalone: true,
  imports: [CommonModule, FormsModule, BranchSelectComponent, YokoIconComponent],
  template: `
    @if (statusBanner()) {
      <div class="px-3 py-2 bg-[#EBFBEE] border-b border-[#C7EFCF] text-xs text-[#2B8A3E] font-medium">
        {{ statusBanner() }}
      </div>
    }
    @if (errorBanner()) {
      <div class="px-3 py-2 bg-[#FFF5F5] border-b border-[#FAD1D1] text-xs text-[#C92A2A] font-medium">
        {{ errorBanner() }}
      </div>
    }

    @if (repo(); as r) {
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-px bg-line-soft border-b border-line-soft">
        <!-- 1. General & Merge Strategy Settings -->
        <div class="bg-white px-3 py-2 space-y-2">
          <h2 class="text-sm font-semibold text-ink-1">1. General &amp; merge options</h2>
          <form (ngSubmit)="saveGeneral()" class="space-y-3 text-xs">
            <div>
              <label for="settings-desc" class="block font-medium text-ink-1 mb-1">Description</label>
              <input id="settings-desc" type="text" name="desc" [(ngModel)]="r.description" class="e-input text-xs" />
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <div>
                <label id="settings-default-branch-label" for="settings-default-branch" class="block font-medium text-ink-1 mb-1">Default branch</label>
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
                <label for="settings-vis" class="block font-medium text-ink-1 mb-1">Visibility</label>
                <select id="settings-vis" name="vis" [(ngModel)]="r.visibility" class="e-select text-xs">
                  <option value="private">Private</option>
                  <option value="internal">Internal</option>
                </select>
              </div>
              <div>
                <label for="settings-strategy" class="block font-medium text-ink-1 mb-1">Default merge strategy</label>
                <select id="settings-strategy" name="strategy" [(ngModel)]="r.defaultMergeStrategy" class="e-select text-xs">
                  <option value="merge">Merge commit (--no-ff)</option>
                  <option value="squash">Squash merge</option>
                </select>
              </div>
            </div>
            <div class="space-y-1.5 pt-1 text-ink-2">
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="allowMerge" [(ngModel)]="r.allowMergeCommit" />
                <span>Allow merge commits (<code class="font-mono">--no-ff</code>)</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="allowSquash" [(ngModel)]="r.allowSquashMerge" />
                <span>Allow squash merges</span>
              </label>
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="autoDel" [(ngModel)]="r.autoDeleteSourceBranch" />
                <span>Automatically delete source branch after Pull Request merge</span>
              </label>
            </div>
            <button type="submit" class="e-btn e-btn-primary text-xs">
              Save general settings
            </button>
          </form>
        </div>

        <!-- 2. Collaborators & Fine-Grained RBAC -->
        <div class="bg-white px-3 py-2 space-y-2">
          <h2 class="text-sm font-semibold text-ink-1">2. Collaborators &amp; IAP RBAC</h2>
          <form (ngSubmit)="addCollaborator()" class="flex flex-col sm:flex-row items-stretch sm:items-center gap-2 text-xs">
            <input type="email" name="collabEmail" [(ngModel)]="newCollabEmail" required placeholder="engineer@company.com"
                   class="e-input w-full sm:flex-1 text-xs" />
            <select name="collabRole" [(ngModel)]="newCollabRole" class="e-select w-full sm:w-auto text-xs">
              <option value="read">read</option>
              <option value="write">write</option>
              <option value="admin">admin</option>
            </select>
            <button type="submit" class="e-btn e-btn-primary w-full sm:w-auto text-xs">
              Grant
            </button>
          </form>

          <div class="divide-y divide-line-soft border border-line rounded-md">
            @for (c of collaborators(); track c.email) {
              <div class="px-3 py-2 flex items-center justify-between text-xs">
                <div class="truncate max-w-[200px] xs:max-w-xs">
                  <span class="font-medium text-ink-1">{{ c.email }}</span>
                  <span class="ml-2 e-pill e-pill-neutral text-[11px]">{{ c.role }}</span>
                </div>
                <button type="button" (click)="removeCollaborator(c.email)"
                        class="text-[#C92A2A] hover:underline cursor-pointer text-xs shrink-0 ml-2">Remove</button>
              </div>
            } @empty {
              <div class="p-3 text-xs text-ink-3 text-center">No additional collaborators configured.</div>
            }
          </div>
        </div>

        <!-- 3. Protected Branches & CODEOWNERS -->
        <div class="bg-white px-3 py-2 space-y-2">
          <h2 class="text-sm font-semibold text-ink-1">3. Protected branches &amp; CODEOWNERS</h2>

          <!-- Per-branch quick toggle (GITS-8): protected = no force-push, no deletion -->
          <div class="space-y-2">
            <p class="text-xs text-ink-2">
              Protected branches cannot be force-pushed or deleted. Toggle any branch below, or use the rule form for patterns
              (e.g. <code class="font-mono">release/*</code>) and review requirements.
            </p>
            <div class="divide-y divide-line-soft border border-line rounded-md">
              @for (b of branchList(); track b.refName) {
                <div class="px-3 py-2 flex items-center justify-between text-xs gap-2">
                  <div class="flex items-center gap-2 min-w-0">
                    <code class="font-mono font-semibold text-ink-1 truncate">{{ b.name }}</code>
                    @if (b.isDefault) {
                      <span class="e-pill e-pill-accent text-[11px] shrink-0">default</span>
                    }
                    @if (b.isProtected) {
                      <span class="e-pill e-pill-warn text-[11px] shrink-0">protected</span>
                    }
                  </div>
                  <label class="flex items-center gap-2 shrink-0 cursor-pointer">
                    <span class="text-ink-2">{{ b.isProtected ? 'Protected' : 'Unprotected' }}</span>
                    <input type="checkbox" [attr.aria-label]="'Protect branch ' + b.name"
                           [checked]="!!b.isProtected" [disabled]="togglingBranch() === b.name"
                           (change)="toggleBranchProtected(b, $any($event.target))" />
                  </label>
                </div>
              } @empty {
                <div class="p-3 text-xs text-ink-3 text-center">No branches yet. Push a branch to protect it.</div>
              }
            </div>
          </div>

          <h3 class="text-xs font-semibold text-ink-1 pt-2">Advanced protection rules</h3>
          <form (ngSubmit)="saveProtection()" class="space-y-3 text-xs">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label class="block font-medium text-ink-1 mb-1">Branch pattern</label>
                <input type="text" name="pattern" [(ngModel)]="protForm.pattern" required placeholder="main or release/*"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Required approvals</label>
                <input type="number" name="approvals" [(ngModel)]="protForm.requiredApprovals" min="0" max="10"
                       class="e-input font-mono text-xs" />
              </div>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 text-ink-2">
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
              <label class="flex items-center space-x-2">
                <input type="checkbox" name="requireBuild" [(ngModel)]="protForm.requirePassingBuild" />
                <span>Require passing Cloud Build check</span>
              </label>
            </div>
            <div class="flex items-center gap-3">
              <button type="submit" class="e-btn e-btn-primary text-xs">
                {{ editingProtection() ? 'Save rule changes' : 'Upsert branch protection' }}
              </button>
              @if (editingProtection(); as editing) {
                <span class="text-ink-3">Editing <code class="font-mono">{{ editing.pattern }}</code></span>
                <button type="button" (click)="cancelEditProtection()"
                        class="text-ink-2 hover:underline cursor-pointer">Cancel</button>
              }
            </div>
          </form>

          <div class="divide-y divide-line-soft border border-line rounded-md">
            @for (bp of protections(); track bp.id) {
              <div class="px-3 py-2 flex items-center justify-between text-xs">
                <div>
                  <code class="font-mono font-semibold text-ink-1">{{ bp.pattern }}</code>
                  <span class="text-ink-3 ml-2">
                    {{ bp.requiredApprovals }} approval(s)
                    {{ bp.requireCodeOwners ? '• CODEOWNERS' : '' }}
                    {{ bp.requirePassingBuild ? '• Passing build' : '' }}
                    {{ bp.blockDirectPush ? '• No direct push' : '' }}
                    {{ bp.blockForcePush ? '• No force push' : '' }}
                    {{ bp.blockDeletion ? '• No deletion' : '' }}
                  </span>
                </div>
                <div class="flex items-center gap-3 shrink-0">
                  <button type="button" (click)="editProtection(bp)"
                          class="text-accent-hover hover:underline cursor-pointer">Edit</button>
                  <button type="button" (click)="deleteProtection(bp.id)"
                          class="text-[#C92A2A] hover:underline cursor-pointer">Delete</button>
                </div>
              </div>
            }
          </div>
        </div>

        <!-- 4. Built-in Pre-Receive Policy Hooks -->
        <div class="bg-white px-3 py-2 space-y-2">
          <h2 class="text-sm font-semibold text-ink-1">4. Pre-receive policy hooks</h2>
          <form (ngSubmit)="saveHooks()" class="space-y-3 text-xs">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label class="block font-medium text-ink-1 mb-1">Commit message regex</label>
                <input type="text" name="commitRegex" [(ngModel)]="hooks().commitMsgRegex" placeholder="^(feat|fix|chore):"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Branch name regex</label>
                <input type="text" name="branchRegex" [(ngModel)]="hooks().branchNameRegex" placeholder="^(main|feature/.*)$"
                       class="e-input font-mono text-xs" />
              </div>
            </div>
            <div>
              <label class="block font-medium text-ink-1 mb-1">Max blob file size (bytes, 0 = unlimited)</label>
              <input type="number" name="maxBytes" [(ngModel)]="hooks().maxFileSizeBytes"
                     class="e-input font-mono text-xs" />
            </div>
            <label class="flex items-center space-x-2 text-ink-2">
              <input type="checkbox" name="secretScan" [(ngModel)]="hooks().enableSecretScan" />
              <span>Block pushes containing GCP service account keys, AWS keys, private keys, or tokens</span>
            </label>
            <button type="submit" class="e-btn e-btn-primary text-xs">
              Save pre-receive policy
            </button>
          </form>
        </div>

        <!-- 5. Outbound Async Webhooks -->
        <div class="bg-white px-3 py-2 space-y-2">
          <h2 class="text-sm font-semibold text-ink-1">5. Outbound webhooks (HMAC-SHA256)</h2>
          <form (ngSubmit)="createWebhook()" class="space-y-2.5 text-xs">
            <input type="url" name="whUrl" [(ngModel)]="newWebhookUrl" required placeholder="https://ci.example.com/webhook"
                   class="e-input text-xs" />
            <div class="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
              <input type="text" name="whSecret" [(ngModel)]="newWebhookSecret" placeholder="HMAC secret"
                     class="e-input flex-1 text-xs" />
              <button type="submit" class="e-btn e-btn-primary text-xs">
                Add webhook
              </button>
            </div>
          </form>
          <div class="divide-y divide-line-soft border border-line rounded-md">
            @for (wh of webhooks(); track wh.id) {
              <div class="px-3 py-2 flex items-center justify-between text-xs">
                <span class="font-mono truncate max-w-xs text-ink-1">{{ wh.targetUrl }}</span>
                <button type="button" (click)="deleteWebhook(wh.id)"
                        class="text-[#C92A2A] hover:underline cursor-pointer">Delete</button>
              </div>
            }
          </div>
        </div>

        <!-- 6. CSR Pattern A Write-Through Mirror -->
        <div class="bg-white px-3 py-2 space-y-2">
          <div class="flex items-center justify-between">
            <h2 class="text-sm font-semibold text-ink-1">6. CSR write-through mirror</h2>
            @if (r.csrLastSyncStatus) {
              <span class="e-pill e-pill-warn text-[11px]">
                Status: {{ r.csrLastSyncStatus }}
              </span>
            }
          </div>
          <form (ngSubmit)="saveCSRMirror()" class="space-y-3 text-xs">
            <div class="grid grid-cols-2 gap-3">
              <div>
                <label class="block font-medium text-ink-1 mb-1">GCP project ID</label>
                <input type="text" name="csrProj" [(ngModel)]="r.csrProject" placeholder="my-gcp-project"
                       class="e-input text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">CSR repo name</label>
                <input type="text" name="csrRepo" [(ngModel)]="r.csrRepoName" placeholder="my-csr-repo"
                       class="e-input text-xs" />
              </div>
            </div>
            <label class="flex items-center space-x-2 text-ink-2">
              <input type="checkbox" name="csrMirror" [(ngModel)]="r.csrWriteThroughMirror" />
              <span>Automatically <code class="font-mono">git push --mirror</code> to CSR after every push or PR merge</span>
            </label>
            <div class="flex items-center space-x-2">
              <button type="submit" class="e-btn e-btn-primary text-xs">
                Save CSR mirror config
              </button>
              @if (r.csrProject && r.csrRepoName) {
                <button type="button" (click)="syncCSRNow()" class="e-btn e-btn-outline text-xs">
                  <app-yoko-icon name="repeat" [size]="16"></app-yoko-icon>
                  <span>Sync Now</span>
                </button>
              }
            </div>
          </form>
        </div>

        <!-- 7. Cloud Build on push (GITS-36: same card, heading and spacing as the other settings) -->
        <div class="bg-white lg:col-span-2 px-3 py-2 space-y-2">
          <div class="flex items-center justify-between gap-2">
            <h2 class="text-sm font-semibold text-ink-1">7. Cloud Build on push</h2>
            @if (r.cloudBuildLastStatus) {
              <span class="e-pill e-pill-warn text-[11px] min-w-0 truncate">
                Status: {{ r.cloudBuildLastStatus }}@if (r.cloudBuildLastBuildId) { ({{ r.cloudBuildLastBuildId }}) }
              </span>
            }
          </div>
          <p class="text-xs text-ink-2">
            Trigger Google Cloud Build directly on branch pushes using IAP-authenticated clone.
          </p>
          <form (ngSubmit)="saveCloudBuild()" class="space-y-3 text-xs">
            <label class="flex items-center space-x-2 text-ink-2">
              <input type="checkbox" name="cbEnabled" [(ngModel)]="r.cloudBuildEnabled" />
              <span>Enable Cloud Build trigger on branch push</span>
            </label>
            <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
              <div>
                <label class="block font-medium text-ink-1 mb-1">Region</label>
                <input type="text" name="cbRegion" [(ngModel)]="r.cloudBuildRegion" placeholder="europe-west3"
                       class="e-input text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Config path</label>
                <input type="text" name="cbConfig" [(ngModel)]="r.cloudBuildConfigPath" placeholder="cloudbuild.yaml"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Branch regex (optional)</label>
                <input type="text" name="cbBranchRegex" [(ngModel)]="r.cloudBuildBranchRegex" placeholder="^(main|feat/.*)$"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Exclude branch regex (optional)</label>
                <input type="text" name="cbExcludeBranchRegex" [(ngModel)]="r.cloudBuildExcludeBranchRegex" placeholder="^feat/wip-.*$"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Tag regex (optional)</label>
                <input type="text" name="cbTagRegex" [(ngModel)]="r.cloudBuildTagRegex" placeholder="^v[0-9]+\\.[0-9]+\\.[0-9]+$"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Service account (optional)</label>
                <input type="text" name="cbSA" [(ngModel)]="r.cloudBuildServiceAccount" placeholder="jynko-git-build@project.iam.gserviceaccount.com"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Included paths (comma-separated, optional)</label>
                <input type="text" name="cbIncludedPaths" [(ngModel)]="cbIncludedPathsText" placeholder="services/api/**, pkg/**"
                       class="e-input font-mono text-xs" />
              </div>
              <div>
                <label class="block font-medium text-ink-1 mb-1">Ignored paths (comma-separated, optional)</label>
                <input type="text" name="cbIgnoredPaths" [(ngModel)]="cbIgnoredPathsText" placeholder="docs/**, **/*.md"
                       class="e-input font-mono text-xs" />
              </div>
            </div>
            <div class="flex items-center space-x-2">
              <button type="submit" class="e-btn e-btn-primary text-xs">
                Save Cloud Build config
              </button>
              @if (r.cloudBuildEnabled) {
                <button type="button" (click)="triggerCloudBuildNow()" class="e-btn e-btn-outline text-xs">
                  <app-yoko-icon name="repeat" [size]="16"></app-yoko-icon>
                  <span>Run build now</span>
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
  cbIncludedPathsText = '';
  cbIgnoredPathsText = '';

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
        this.cbIncludedPathsText = (res.repository?.cloudBuildIncludedPaths || []).join(', ');
        this.cbIgnoredPathsText = (res.repository?.cloudBuildIgnoredPaths || []).join(', ');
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
      dismissStaleReviews: true,
      requirePassingBuild: false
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

  saveCloudBuild(): void {
    const r = this.repo();
    if (!r) {
      return;
    }
    this.api
      .configureCloudBuild(this.owner(), this.repoName(), {
        cloudBuildEnabled: !!r.cloudBuildEnabled,
        cloudBuildRegion: r.cloudBuildRegion || '',
        cloudBuildBranchRegex: r.cloudBuildBranchRegex || '',
        cloudBuildExcludeBranchRegex: r.cloudBuildExcludeBranchRegex || '',
        cloudBuildTagRegex: r.cloudBuildTagRegex || '',
        cloudBuildIncludedPaths: this.parseCSV(this.cbIncludedPathsText),
        cloudBuildIgnoredPaths: this.parseCSV(this.cbIgnoredPathsText),
        cloudBuildConfigPath: r.cloudBuildConfigPath || '',
        cloudBuildServiceAccount: r.cloudBuildServiceAccount || ''
      })
      .subscribe({
        next: (updated) => {
          this.repo.set(updated);
          this.cbIncludedPathsText = (updated.cloudBuildIncludedPaths || []).join(', ');
          this.cbIgnoredPathsText = (updated.cloudBuildIgnoredPaths || []).join(', ');
          this.ctx.loadRepository(this.owner(), this.repoName());
          this.flashStatus('Cloud Build trigger settings updated.');
        },
        error: (err) => this.errorBanner.set(err?.error?.error || 'Failed to configure Cloud Build')
      });
  }

  private parseCSV(raw: string): string[] {
    return raw
      .split(',')
      .map((s) => s.trim())
      .filter((s) => s.length > 0);
  }

  triggerCloudBuildNow(): void {
    this.api.triggerCloudBuild(this.owner(), this.repoName()).subscribe({
      next: (res) => {
        this.flashStatus(`Cloud Build triggered (${res.buildId || 'submitted'}).`);
        this.loadSettings();
      },
      error: (err) => this.errorBanner.set(err?.error?.error || 'Failed to trigger Cloud Build')
    });
  }
}
