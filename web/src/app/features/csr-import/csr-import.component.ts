import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { ApiService } from '../../core/services/api.service';
import { CSRRepoInfo } from '../../core/models/api.models';

@Component({
  selector: 'app-csr-import',
  standalone: true,
  imports: [CommonModule, FormsModule],
  template: `
    <div class="space-y-6">
      <div class="card p-6">
        <div class="flex flex-col md:flex-row md:items-center justify-between gap-4">
          <div>
            <div class="flex items-center flex-wrap gap-2">
              <h1 class="text-base sm:text-lg font-semibold text-foreground">Cloud Source Repositories (CSR) Migration &amp; Mirror Hub</h1>
              <span class="badge" data-variant="warning">Pattern A Write-Through</span>
            </div>
            <p class="text-xs text-muted-foreground mt-1">
              Discover repositories in Google Cloud Source Repositories, import all branches &amp; tags into GCS + Firestore, and optionally keep CSR synchronized on every push or PR merge.
            </p>
          </div>
          <form (ngSubmit)="discoverRepos()" class="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
            <input type="text" name="gcpProject" [(ngModel)]="gcpProject" placeholder="GCP Project ID (e.g. my-gcp-project)" required
                   class="ot-input w-full sm:w-64 text-sm" />
            <button type="submit" [disabled]="loading()"
                    class="ot-btn small whitespace-nowrap">
              {{ loading() ? 'Scanning...' : 'List CSR Repos' }}
            </button>
          </form>
        </div>
      </div>

      @if (errorMsg()) {
        <div role="alert" class="ot-alert text-sm" data-variant="danger">
          {{ errorMsg() }}
        </div>
      }

      @if (csrRepos().length > 0) {
        <div class="card overflow-hidden">
          <div class="px-5 py-3.5 border-b border-border bg-faint flex items-center justify-between">
            <span class="text-xs font-semibold text-foreground">Discovered CSR Repositories in <code class="code-font">{{ gcpProject }}</code></span>
            <span class="text-xs text-muted-foreground">{{ csrRepos().length }} repository(s)</span>
          </div>
          <div class="table-scroll-container">
            <table class="w-full text-left border-collapse text-sm responsive-data-table">
              <thead>
                <tr class="border-b border-border text-xs text-muted-foreground bg-faint">
                  <th class="py-2.5 px-4 font-medium">CSR Repository</th>
                  <th class="py-2.5 px-4 font-medium">Remote URL</th>
                  <th class="py-2.5 px-4 font-medium">Status</th>
                  <th class="py-2.5 px-4 font-medium text-right">Action</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-border">
                @for (item of csrRepos(); track item.fullName) {
                  <tr class="hover:bg-faint">
                    <td data-label="CSR Repository" class="py-3 px-4 font-medium text-foreground code-font">{{ item.name }}</td>
                    <td data-label="Remote URL" class="py-3 px-4 text-xs text-muted-foreground code-font truncate max-w-xs">{{ item.url }}</td>
                    <td data-label="Status" class="py-3 px-4">
                      @if (item.alreadyImported) {
                        <span class="badge" data-variant="success">
                          Imported ({{ item.importedRepoId }})
                        </span>
                      } @else {
                        <span class="badge outline">
                          Ready to Import
                        </span>
                      }
                    </td>
                    <td data-label="Action" class="py-3 px-4 text-right">
                      <button type="button" (click)="prefillImport(item)"
                              class="ot-btn outline xs">
                        Select for Import
                      </button>
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        </div>
      }

      <!-- Direct / 1-Click Import Form -->
      <div class="card p-6 max-w-2xl">
        <h2 class="text-base font-semibold text-foreground mb-1">Import CSR Repository into jynko Git Server</h2>
        <p class="text-xs text-muted-foreground mb-4">
          Clones <code class="code-font">--bare</code> from Cloud Source Repositories, compacts initial packfiles to GCS, and records all branch/tag refs in Firestore.
        </p>

        <form (ngSubmit)="runImport()" class="space-y-4 text-sm">
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label class="block text-xs font-medium text-foreground mb-1">Source GCP Project ID</label>
              <input type="text" name="importProject" [(ngModel)]="importForm.gcpProject" required placeholder="my-gcp-project"
                     class="ot-input w-full text-sm" />
            </div>
            <div>
              <label class="block text-xs font-medium text-foreground mb-1">Source CSR Repository Name</label>
              <input type="text" name="csrRepoName" [(ngModel)]="importForm.csrRepoName" required placeholder="legacy-monorepo"
                     class="ot-input w-full text-sm" />
            </div>
            <div>
              <label class="block text-xs font-medium text-foreground mb-1">Target Owner</label>
              <input type="text" name="owner" [(ngModel)]="importForm.owner" required
                     class="ot-input w-full text-sm" />
            </div>
            <div>
              <label class="block text-xs font-medium text-foreground mb-1">Target Repository Name</label>
              <input type="text" name="targetRepoName" [(ngModel)]="importForm.targetRepoName" required placeholder="legacy-monorepo"
                     class="ot-input w-full text-sm" />
            </div>
          </div>

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label class="block text-xs font-medium text-foreground mb-1">Description</label>
              <input type="text" name="description" [(ngModel)]="importForm.description" placeholder="Imported from CSR"
                     class="ot-input w-full text-sm" />
            </div>
            <div>
              <label class="block text-xs font-medium text-foreground mb-1">Visibility</label>
              <select name="visibility" [(ngModel)]="importForm.visibility"
                      class="ot-input w-full text-sm">
                <option value="private">Private</option>
                <option value="internal">Internal</option>
              </select>
            </div>
          </div>

          <label class="ot-alert flex items-start space-x-2.5 cursor-pointer" data-variant="warning">
            <input type="checkbox" name="enableWriteThroughMirror" [(ngModel)]="importForm.enableWriteThroughMirror" class="mt-0.5" />
            <span class="text-xs text-foreground">
              <strong class="font-semibold">Enable Pattern A Write-Through Mirror to CSR</strong><br />
              Automatically runs <code class="code-font">git push --mirror</code> back to CSR after every push or Pull Request merge so legacy Cloud Build triggers continue firing seamlessly.
            </span>
          </label>

          <button type="submit" [disabled]="importing()"
                  class="ot-btn small">
            {{ importing() ? 'Importing Repository...' : 'Import Repository from CSR' }}
          </button>
        </form>
      </div>
    </div>
  `
})
export class CsrImportComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly router = inject(Router);

  gcpProject = '';
  readonly csrRepos = signal<CSRRepoInfo[]>([]);
  readonly loading = signal<boolean>(false);
  readonly importing = signal<boolean>(false);
  readonly errorMsg = signal<string>('');

  importForm = {
    gcpProject: '',
    csrRepoName: '',
    owner: 'dev',
    targetRepoName: '',
    description: '',
    visibility: 'private',
    enableWriteThroughMirror: true
  };

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => {
        if (me.defaultOwner) {
          this.importForm.owner = me.defaultOwner;
        }
      }
    });
  }

  discoverRepos(): void {
    if (!this.gcpProject.trim()) {
      return;
    }
    this.loading.set(true);
    this.errorMsg.set('');
    this.api.listCSRRepos(this.gcpProject.trim()).subscribe({
      next: (res) => {
        this.csrRepos.set(res.repositories || []);
        this.importForm.gcpProject = this.gcpProject.trim();
        this.loading.set(false);
      },
      error: (err) => {
        this.errorMsg.set(err?.error?.error || 'Failed to list Cloud Source Repositories');
        this.loading.set(false);
      }
    });
  }

  prefillImport(item: CSRRepoInfo): void {
    this.importForm.gcpProject = item.gcpProject;
    this.importForm.csrRepoName = item.name;
    this.importForm.targetRepoName = item.name;
    this.importForm.description = `Migrated from CSR ${item.gcpProject}/${item.name}`;
  }

  runImport(): void {
    this.importing.set(true);
    this.errorMsg.set('');
    this.api.importCSRRepo(this.importForm).subscribe({
      next: (repo) => {
        this.importing.set(false);
        this.router.navigate(['/r', repo.owner, repo.name]);
      },
      error: (err) => {
        this.importing.set(false);
        this.errorMsg.set(err?.error?.error || 'Failed to import CSR repository');
      }
    });
  }
}
