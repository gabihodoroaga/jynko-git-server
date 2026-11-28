import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { ApiService } from '../../core/services/api.service';

@Component({
  selector: 'app-repo-create',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink],
  template: `
    <div class="max-w-2xl mx-auto space-y-6">
      <!-- Breadcrumb / Back Link -->
      <div>
        <a routerLink="/" class="inline-flex items-center space-x-1.5 text-xs font-medium text-muted-foreground hover:text-foreground transition">
          <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10 19l-7-7m0 0l7-7m-7 7h18"></path>
          </svg>
          <span>Back to repositories</span>
        </a>
      </div>

      <!-- Main Creation Card -->
      <div class="card p-6 sm:p-8 space-y-6">
        <div class="border-b border-border pb-4">
          <h1 class="text-xl font-semibold text-foreground">Create a new repository</h1>
          <p class="text-xs text-muted-foreground mt-1">
            A repository contains all project files, revisions, commit history, and branches. Backed atomically by Google Cloud Storage and Firestore.
          </p>
        </div>

        @if (createError()) {
          <div role="alert" class="ot-alert flex items-start space-x-2" data-variant="danger">
            <span class="text-danger font-bold">✕</span>
            <div class="flex-1">{{ createError() }}</div>
          </div>
        }

        <form (ngSubmit)="onSubmit()" class="space-y-5 text-sm">
          <!-- Owner & Repo Name -->
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-4 items-end">
            <div>
              <label class="block text-xs font-semibold text-foreground mb-1.5">Owner / Namespace</label>
              <input type="text"
                     name="owner"
                     [(ngModel)]="owner"
                     required
                     placeholder="owner"
                     class="ot-input w-full font-medium" />
            </div>

            <div class="sm:col-span-2">
              <label class="block text-xs font-semibold text-foreground mb-1.5">
                Repository name <span class="text-danger">*</span>
              </label>
              <input type="text"
                     name="name"
                     [(ngModel)]="name"
                     required
                     placeholder="e.g. backend-api"
                     class="ot-input w-full font-medium" />
            </div>
          </div>

          <!-- Live Preview URL -->
          @if (name.trim()) {
            <div class="text-[11px] text-muted-foreground bg-faint border border-border rounded px-3 py-2 flex items-center space-x-1.5 overflow-x-auto">
              <span class="font-medium">Clone URL will be:</span>
              <code class="code-font text-foreground font-medium select-all">{{ previewUrl() }}</code>
            </div>
          }

          <!-- Description -->
          <div>
            <label class="block text-xs font-semibold text-foreground mb-1.5">
              Description <span class="text-muted-foreground font-normal">(optional)</span>
            </label>
            <input type="text"
                   name="description"
                   [(ngModel)]="description"
                   placeholder="Short summary of this repository's purpose"
                   class="ot-input w-full" />
          </div>

          <!-- Visibility Radio Cards -->
          <div class="space-y-2 pt-2 border-t border-border">
            <label class="block text-xs font-semibold text-foreground">Visibility</label>

            <!-- Private Option -->
            <label class="flex items-start p-3.5 rounded border cursor-pointer transition"
                   [class]="visibility === 'private' ? 'bg-faint border-foreground' : 'bg-card border-border hover:bg-faint'">
              <input type="radio"
                     name="visibility"
                     value="private"
                     [(ngModel)]="visibility"
                     class="mt-1" />
              <div class="ml-3 space-y-0.5">
                <div class="flex items-center space-x-2">
                  <span class="text-sm font-semibold text-foreground">Private</span>
                  <span class="badge outline">Default</span>
                </div>
                <p class="text-xs text-muted-foreground">
                  You choose who can see and commit to this repository. Collaborators can be managed in repository settings.
                </p>
              </div>
            </label>

            <!-- Internal Option -->
            <label class="flex items-start p-3.5 rounded border cursor-pointer transition"
                   [class]="visibility === 'internal' ? 'bg-faint border-foreground' : 'bg-card border-border hover:bg-faint'">
              <input type="radio"
                     name="visibility"
                     value="internal"
                     [(ngModel)]="visibility"
                     class="mt-1" />
              <div class="ml-3 space-y-0.5">
                <div class="flex items-center space-x-2">
                  <span class="text-sm font-semibold text-foreground">Internal</span>
                  <span class="badge" data-variant="secondary">Organization</span>
                </div>
                <p class="text-xs text-muted-foreground">
                  All users authenticated through Google Cloud IAP can view and clone this repository.
                </p>
              </div>
            </label>
          </div>

          <!-- Action Buttons -->
          <div class="pt-4 border-t border-border flex items-center justify-between gap-3">
            <a routerLink="/"
               class="ot-btn outline small">
              Cancel
            </a>
            <button type="submit"
                    [disabled]="creating() || !name.trim()"
                    class="ot-btn small">
              @if (creating()) {
                <svg class="animate-spin -ml-1 mr-1.5 h-3.5 w-3.5" fill="none" viewBox="0 0 24 24">
                  <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                  <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z"></path>
                </svg>
                <span>Creating repository...</span>
              } @else {
                <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4"></path>
                </svg>
                <span>Create repository</span>
              }
            </button>
          </div>
        </form>
      </div>
    </div>
  `
})
export class RepoCreateComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly router = inject(Router);

  owner = 'dev';
  name = '';
  description = '';
  visibility: 'private' | 'internal' = 'private';

  readonly creating = signal<boolean>(false);
  readonly createError = signal<string>('');

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => {
        if (me.defaultOwner) {
          this.owner = me.defaultOwner;
        }
      }
    });
  }

  previewUrl(): string {
    const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
    const o = this.owner.trim() || 'owner';
    const n = this.name.trim() || 'repo';
    return `${origin}/git/${o}/${n}.git`;
  }

  onSubmit(): void {
    const o = this.owner.trim();
    const n = this.name.trim();
    if (!o || !n) {
      this.createError.set('Owner and repository name are required.');
      return;
    }

    this.creating.set(true);
    this.createError.set('');

    this.api.createRepo({
      owner: o,
      name: n,
      description: this.description.trim(),
      visibility: this.visibility
    }).subscribe({
      next: (created) => {
        this.creating.set(false);
        this.router.navigate(['/r', created.owner, created.name]);
      },
      error: (err) => {
        this.creating.set(false);
        this.createError.set(err?.error?.error || 'Failed to create repository');
      }
    });
  }
}
