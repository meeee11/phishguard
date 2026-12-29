package flow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"phishguard/internal/domain/flow"
	"phishguard/internal/store"
	"phishguard/pkg/i18n"
)

type Editor struct{ store editorStore }

type editorStore interface {
	store.ScenarioStore
	store.TxRunner
}

func NewEditor(st editorStore) *Editor { return &Editor{store: st} }

func (e *Editor) runPageTx(ctx context.Context, scenarioID string, fn func(context.Context, store.Scenario, []store.ScenarioTransition) error) error {
	return e.store.RunInTx(ctx, func(txCtx context.Context) error {
		sc, err := e.store.GetScenario(txCtx, scenarioID)
		if err != nil {
			return err
		}
		trs, err := e.store.ListAllScenarioTransitions(txCtx, scenarioID)
		if err != nil {
			return err
		}
		return fn(txCtx, sc, trs)
	})
}

func (e *Editor) UpdatePage(ctx context.Context, page store.ScenarioPage, oldPath string) (store.ScenarioPage, error) {
	if flow.CanonicalPagePath(oldPath) == flow.CanonicalPagePath(page.Path) {
		return e.store.UpdateScenarioPage(ctx, page)
	}
	var updated store.ScenarioPage
	err := e.runPageTx(ctx, page.ScenarioID, func(txCtx context.Context, sc store.Scenario, trs []store.ScenarioTransition) error {
		var err error
		if updated, err = e.store.UpdateScenarioPage(txCtx, page); err != nil {
			return err
		}
		for _, tr := range trs {
			rewritten, changed, err := flow.RewriteTransitionPageRefs(tr.ActionType, tr.ActionConfig, page.ID, oldPath, page.Path)
			if err != nil {
				return localizeActionConfigError(ctx, err)
			}
			if changed {
				tr.ActionConfig = rewritten
				if _, err := e.store.UpdateScenarioTransition(txCtx, tr); err != nil {
					return err
				}
			}
		}
		if flow.CanonicalPagePath(sc.CompletionPath) == flow.CanonicalPagePath(oldPath) {
			sc.CompletionPath = flow.CanonicalPagePath(page.Path)
			_, err = e.store.UpdateScenario(txCtx, sc)
		}
		return err
	})
	return updated, err
}

func (e *Editor) DeletePage(ctx context.Context, page store.ScenarioPage) error {
	return e.runPageTx(ctx, page.ScenarioID, func(txCtx context.Context, sc store.Scenario, trs []store.ScenarioTransition) error {
		pageCanon := flow.CanonicalPagePath(page.Path)
		completionCleared := flow.CanonicalPagePath(sc.CompletionPath) == pageCanon
		if completionCleared {
			sc.CompletionPath = ""
		}
		for _, tr := range trs {
			del := tr.FromPageID == page.ID
			if !del {
				refs, err := flow.ExtractTransitionTargetRefs(tr.ActionType, tr.ActionConfig)
				if err != nil {
					return localizeActionConfigError(ctx, err)
				}
				del = slices.ContainsFunc(refs, func(ref flow.TargetPageRef) bool {
					return (ref.TargetPageID != "" && ref.TargetPageID == page.ID) || (ref.Path != "" && ref.Path == pageCanon)
				})
			}
			if del {
				if err := e.store.DeleteScenarioTransition(txCtx, tr.ID); err != nil {
					return err
				}
			}
		}
		if err := e.store.DeleteScenarioPage(txCtx, page.ID); err != nil {
			return err
		}
		if sc.EntryPageID != page.ID && !completionCleared {
			return nil
		}
		if sc.EntryPageID == page.ID {
			remaining, _, err := e.store.ListScenarioPages(txCtx, page.ScenarioID)
			if err != nil {
				return err
			}
			sc.EntryPageID = ""
			if len(remaining) > 0 {
				sc.EntryPageID = remaining[0].ID
			}
		}
		_, err := e.store.UpdateScenario(txCtx, sc)
		return err
	})
}

func localizeActionConfigError(ctx context.Context, err error) error {
	if errors.Is(err, flow.ErrActionConfigInvalid) {
		return fmt.Errorf("%s: %w", i18n.T(ctx, "flow.action_config_invalid"), err)
	}
	if errors.Is(err, flow.ErrActionConfigEncodeFailed) {
		return fmt.Errorf("%s: %w", i18n.T(ctx, "flow.action_config_encode_failed"), err)
	}
	return err
}
