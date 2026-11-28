import { Component, computed, input, signal } from '@angular/core';

/**
 * "Quick setup" instructions for an empty repository (no commits yet).
 * Shown on both the Overview and the Code tab (GITS-12).
 */
@Component({
  selector: 'app-repo-quickstart',
  standalone: true,
  template: `
    <div class="card p-6 space-y-5">
      <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pb-3 border-b border-border">
        <div>
          <h3 class="text-base font-semibold text-foreground">Quick Setup — Push Your First Commit</h3>
          <p class="text-xs text-muted-foreground mt-0.5">This bare repository is initialized and ready to receive Git pushes over Smart HTTP.</p>
        </div>
        <div class="ot-tablist text-xs font-medium">
          <button type="button"
                  (click)="setupMode.set('iap')"
                  [attr.aria-pressed]="setupMode() === 'iap'"
                  class="ot-tab">
            <span aria-hidden="true">🔑</span>
            <span>GCP IAP Auth</span>
          </button>
          <button type="button"
                  (click)="setupMode.set('standard')"
                  [attr.aria-pressed]="setupMode() === 'standard'"
                  class="ot-tab">
            Standard / Dev
          </button>
        </div>
      </div>

      @if (setupMode() === 'iap') {
        <div class="space-y-4">
          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-foreground">1. Authenticate &amp; configure Git once</span>
              <button type="button" (click)="copySnippet(jynkoAuthCmd(), 'helper')"
                      class="ot-btn outline xs">
                {{ copiedHelper() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-muted-foreground">
              Runs one-time Google login and configures <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs">git-remote-jynko</code> so tokens auto-refresh silently (~150ms) and never expire:
            </p>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap">{{ jynkoAuthCmd() }}</pre>
          </div>

          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-foreground">2. Create or clone a new repository</span>
              <button type="button" (click)="copySnippet(pushCommands(), 'push')"
                      class="ot-btn outline xs">
                {{ copiedPush() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap">{{ pushCommands() }}</pre>
          </div>

          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-foreground">3. Push an existing repository from the command line (Add Remote)</span>
              <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')"
                      class="ot-btn outline xs">
                {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-muted-foreground">
              Run inside your existing local Git repository directory to link <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs">origin</code> and push all branches &amp; tags:
            </p>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
          </div>

          <div class="ot-alert text-[11px] space-y-1">
            <div class="flex items-center justify-between">
              <span class="font-medium text-foreground">💡 One-off clone without global ~/.gitconfig setup:</span>
              <button type="button" (click)="copySnippet(singleCloneCmd(), 'single')"
                      class="ot-btn outline xs">
                {{ copiedSingle() ? 'Copied!' : 'Copy Single Command' }}
              </button>
            </div>
            <code class="code-font text-[11px] block text-foreground bg-card p-2 rounded border border-border select-all overflow-x-auto">{{ singleCloneCmd() }}</code>
          </div>
        </div>
      } @else {
        <div class="space-y-4">
          <div class="space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-foreground">1. Clone and push initial commit</span>
              <button type="button" (click)="copySnippet(standardPushCommands(), 'push')"
                      class="ot-btn outline xs">
                {{ copiedPush() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap">{{ standardPushCommands() }}</pre>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-foreground">2. Or push an existing repository (Add Remote)</span>
              <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')"
                      class="ot-btn outline xs">
                {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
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
