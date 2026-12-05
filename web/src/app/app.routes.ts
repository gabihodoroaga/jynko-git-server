import { CanActivateFn, Router, Routes } from '@angular/router';
import { inject } from '@angular/core';
import { DashboardComponent } from './features/dashboard/dashboard.component';
import { RepoCreateComponent } from './features/repo-create/repo-create.component';
import { CsrImportComponent } from './features/csr-import/csr-import.component';
import { RepoShellComponent } from './features/repo/repo-shell.component';
import { RepoOverviewComponent } from './features/repo/overview/repo-overview.component';
import { CodeBrowserComponent } from './features/repo/code-browser/code-browser.component';
import { CommitDetailComponent } from './features/repo/commit/commit-detail.component';
import { CompareComponent } from './features/repo/compare/compare.component';
import { PullsListComponent } from './features/repo/pulls/pulls-list.component';
import { PullDetailComponent } from './features/repo/pulls/pull-detail.component';
import { RepoSettingsComponent } from './features/repo/settings/repo-settings.component';
import { isLegacyCodeBrowserQuery, repoCodeCommands } from './shared/utils/repo-routes';

/** GITS-12: old `/r/o/r?path=...` code links now live under `/r/o/r/code`. */
const redirectLegacyCodeLinks: CanActivateFn = (route) => {
  if (!isLegacyCodeBrowserQuery(route.queryParams)) {
    return true;
  }
  const params = route.parent?.params ?? route.params;
  return inject(Router).createUrlTree(repoCodeCommands(params['owner'], params['repo']), {
    queryParams: route.queryParams,
    fragment: route.fragment ?? undefined
  });
};

export const routes: Routes = [
  { path: '', component: DashboardComponent },
  { path: 'new', component: RepoCreateComponent },
  { path: 'repos/new', redirectTo: 'new' },
  { path: 'csr/import', component: CsrImportComponent },
  {
    path: 'r/:owner/:repo',
    component: RepoShellComponent,
    children: [
      { path: '', component: RepoOverviewComponent, canActivate: [redirectLegacyCodeLinks] },
      { path: 'code', component: CodeBrowserComponent },
      // GITS-34: a single commit's diff (files panel + diff, like pull requests)
      { path: 'code/commit/:sha', component: CommitDetailComponent },
      { path: 'compare', component: CompareComponent },
      { path: 'pulls', component: PullsListComponent },
      { path: 'pulls/:number', component: PullDetailComponent },
      { path: 'settings', component: RepoSettingsComponent }
    ]
  },
  { path: '**', redirectTo: '' }
];
