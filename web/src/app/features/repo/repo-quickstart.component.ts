import { Component, computed, input, signal } from '@angular/core';
import { YokoIconComponent } from '../../shared/ui/yoko-icon.component';

/**
 * "Quick setup" instructions for an empty repository (no commits yet).
 * Shown on both the Overview and the Code tab (GITS-12).
 */
@Component({
  selector: 'app-repo-quickstart',
  standalone: true,
  imports: [YokoIconComponent],
  template: `
    <div class="bg-white border-b border-line-soft px-3 sm:px-6 lg:px-8 py-6 space-y-5">
      <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pb-3 border-b border-line-soft">
        <div>
          <h3 class="text-base font-semibold text-ink-1">Quick setup — push your first commit</h3>
          <p class="text-xs text-ink-2 mt-0.5">This bare repository is initialized and ready to receive Git pushes over Smart HTTP.</p>
        </div>
        <div class="e-seg">
          <button type="button"
                  (click)="setupMode.set('iap')"
                  [class.is-active]="setupMode() === 'iap'"
                  class="e-seg-btn">
            <app-yoko-icon name="user" [size]="15"></app-yoko-icon>
            <span>GCP IAP Auth</span>
          </button>
          <button type="button"
                  (click)="setupMode.set('standard')"
                  [class.is-active]="setupMode() === 'standard'"
                  class="e-seg-btn">
            Standard / Dev
          </button>
        </div>
      </div>

      @if (setupMode() === 'iap') {
        <div class="space-y-4">
          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-ink-1">1. Authenticate &amp; configure Git once</span>
              <button type="button" (click)="copySnippet(jynkoAuthCmd(), 'helper')" class="e-btn-row">
                <app-yoko-icon [name]="copiedHelper() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
                <span>{{ copiedHelper() ? 'Copied' : 'Copy commands' }}</span>
              </button>
            </div>
            <p class="text-xs text-ink-2">
              Runs one-time Google login and configures <code class="font-mono bg-surface-chip px-1.5 py-0.5 rounded-sm border border-line-soft">git-remote-jynko</code> so tokens auto-refresh silently (~150ms) and never expire:
            </p>
            <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-3 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ jynkoAuthCmd() }}</pre>
          </div>

          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-ink-1">2. Create or clone a new repository</span>
              <button type="button" (click)="copySnippet(pushCommands(), 'push')" class="e-btn-row">
                <app-yoko-icon [name]="copiedPush() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
                <span>{{ copiedPush() ? 'Copied' : 'Copy commands' }}</span>
              </button>
            </div>
            <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ pushCommands() }}</pre>
          </div>

          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-ink-1">3. Push an existing repository from the command line (add remote)</span>
              <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')" class="e-btn-row">
                <app-yoko-icon [name]="copiedExisting() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
                <span>{{ copiedExisting() ? 'Copied' : 'Copy commands' }}</span>
              </button>
            </div>
            <p class="text-xs text-ink-2">
              Run inside your existing local Git repository directory to link <code class="font-mono bg-surface-chip px-1.5 py-0.5 rounded-sm border border-line-soft">origin</code> and push all branches &amp; tags:
            </p>
            <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
          </div>

          <div class="text-xs text-ink-2 bg-accent-wash border border-accent-line rounded-md p-3 space-y-1.5">
            <div class="flex items-center justify-between gap-2">
              <span class="font-medium text-ink-1 inline-flex items-center gap-1.5">
                <app-yoko-icon name="info" [size]="16" class="text-accent-hover"></app-yoko-icon>
                <span>One-off clone without global ~/.gitconfig setup:</span>
              </span>
              <button type="button" (click)="copySnippet(singleCloneCmd(), 'single')" class="e-btn-row shrink-0">
                <app-yoko-icon [name]="copiedSingle() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
                <span>{{ copiedSingle() ? 'Copied' : 'Copy command' }}</span>
              </button>
            </div>
            <code class="font-mono text-[11px] block text-ink-1 bg-white p-2 rounded-sm border border-accent-line select-all overflow-x-auto">{{ singleCloneCmd() }}</code>
          </div>
        </div>
      } @else {
        <div class="space-y-4">
          <div class="space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-ink-1">1. Clone and push initial commit</span>
              <button type="button" (click)="copySnippet(standardPushCommands(), 'push')" class="e-btn-row">
                <app-yoko-icon [name]="copiedPush() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
                <span>{{ copiedPush() ? 'Copied' : 'Copy commands' }}</span>
              </button>
            </div>
            <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ standardPushCommands() }}</pre>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-ink-1">2. Or push an existing repository (add remote)</span>
              <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')" class="e-btn-row">
                <app-yoko-icon [name]="copiedExisting() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
                <span>{{ copiedExisting() ? 'Copied' : 'Copy commands' }}</span>
              </button>
            </div>
            <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
          </div>
        </div>
      }
    </div>
  `
})
export class RepoQuickstartComponent {
  readonly owner = input.required<string>();
  readonly repo = input.required<string>();
  readonly defaultBranch = input<string>('main');

  readonly origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
  readonly setupMode = signal<'iap' | 'standard'>('iap');
  readonly copiedHelper = signal<boolean>(false);
  readonly copiedPush = signal<boolean>(false);
  readonly copiedExisting = signal<boolean>(false);
  readonly copiedSingle = signal<boolean>(false);

  private readonly remoteUrl = computed(() => `${this.origin}/git/${this.owner()}/${this.repo()}.git`);

  originHost(): string {
    try {
      return new URL(this.origin).host;
    } catch {
      return this.origin.replace(/^https?:\/\//, '');
    }
  }

  jynkoAuthCmd(): string {
    return `jynko login
jynko setup-git --host="${this.originHost()}"`;
  }

  singleCloneCmd(): string {
    return `git -c http.extraHeader="Authorization: Bearer $(jynko token)" clone ${this.remoteUrl()}`;
  }

  pushCommands(): string {
    return `git clone ${this.remoteUrl()}
cd ${this.repo()}
echo "# ${this.repo()}" > README.md
git add README.md
git commit -m "chore: initial commit"
git push -u origin ${this.defaultBranch()}`;
  }

  existingRepoCommands(): string {
    return `cd existing-repo
git remote add origin ${this.remoteUrl()}
git push -u origin --all
git push -u origin --tags`;
  }

  standardPushCommands(): string {
    return this.pushCommands();
  }

  copySnippet(text: string, type: 'helper' | 'push' | 'existing' | 'single'): void {
    if (typeof navigator === 'undefined' || !navigator.clipboard) {
      return;
    }
    navigator.clipboard.writeText(text);
    const flag = {
      helper: this.copiedHelper,
      push: this.copiedPush,
      existing: this.copiedExisting,
      single: this.copiedSingle
    }[type];
    flag.set(true);
    setTimeout(() => flag.set(false), 1800);
  }
}
