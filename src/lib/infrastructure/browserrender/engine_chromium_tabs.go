//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"errors"
	"slices"

	"dockpipe/src/lib/domain/browser"
)

type chromiumTab struct {
	id      uint64
	target  string
	session string
}

func (engine *chromiumEngine) createTab(ctx context.Context) (chromiumTab, error) {
	var target struct {
		ID string `json:"targetId"`
	}
	closeTarget := func(cleanup context.Context) error {
		if target.ID == "" {
			return errors.New("could not identify the Chromium tab")
		}
		return engine.closeTabTarget(cleanup, target.ID)
	}
	create := map[string]string{"url": "about:blank"}
	if err := engine.acquireResource(ctx, "", "Target.createTarget", create, &target, closeTarget); err != nil {
		return chromiumTab{}, err
	}
	if target.ID == "" {
		return chromiumTab{}, errors.New("could not create a Chromium tab")
	}

	var attachment struct {
		SessionID string `json:"sessionId"`
	}
	params := map[string]any{"targetId": target.ID, "flatten": true}
	err := engine.control.request(ctx, "", "Target.attachToTarget", params, &attachment)
	if err == nil && attachment.SessionID == "" {
		err = errors.New("could not attach to the Chromium tab")
	}
	if err == nil {
		err = engine.setTabViewport(ctx, attachment.SessionID, engine.width, engine.height)
	}
	if err != nil {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), chromiumCleanupTimeout)
		defer stop()

		if cleanupErr := closeTarget(cleanup); cleanupErr != nil {
			return chromiumTab{}, errors.Join(err, cleanupErr, engine.Close())
		}
		return chromiumTab{}, err
	}
	engine.nextTab++
	return chromiumTab{id: engine.nextTab, target: target.ID, session: attachment.SessionID}, nil
}

func (engine *chromiumEngine) Tabs(ctx context.Context, action string, id uint64) (browser.TabState, error) {
	var state browser.TabState
	err := engine.operate(ctx, func(ctx context.Context) error {
		switch action {
		case "tab-list":
		case "tab-open":
			if id != 0 {
				return errTabUnknown
			}
			if len(engine.tabs) >= browser.MaxTabs {
				return errTabLimit
			}
			tab, err := engine.createTab(ctx)
			if err != nil {
				return err
			}
			engine.tabs = append(engine.tabs, tab)
			engine.useTab(tab)
		case "tab-select", "tab-close":
			index := slices.IndexFunc(engine.tabs, func(tab chromiumTab) bool { return tab.id == id })
			if index < 0 {
				return errTabUnknown
			}
			if action == "tab-select" {
				if err := engine.selectTab(ctx, engine.tabs[index]); err != nil {
					return err
				}
			} else if err := engine.closeTab(ctx, index); err != nil {
				return err
			}
		default:
			return errTabUnknown
		}

		state = browser.TabState{ActiveTabID: engine.activeTab, Tabs: make([]browser.Tab, 0, len(engine.tabs))}
		for _, tab := range engine.tabs {
			item := browser.Tab{ID: tab.id}
			var selected struct {
				Info struct {
					Address string `json:"url"`
					Title   string `json:"title"`
				} `json:"targetInfo"`
			}
			params := map[string]string{"targetId": tab.target}
			if err := engine.control.request(ctx, "", "Target.getTargetInfo", params, &selected); err == nil {
				item.Title = semanticLabel(selected.Info.Title, maxSemanticName)
				if validAddress(selected.Info.Address) || selected.Info.Address == "about:blank" {
					item.Address = selected.Info.Address
				}
			}
			state.Tabs = append(state.Tabs, item)
		}
		return nil
	})
	return state, err
}

func (engine *chromiumEngine) useTab(tab chromiumTab) {
	if tab.id != engine.activeTab {
		engine.semantic.elements = nil
	}
	engine.activeTab, engine.sessionID = tab.id, tab.session
}

func (engine *chromiumEngine) selectTab(ctx context.Context, tab chromiumTab) error {
	if tab.id == engine.activeTab {
		return nil
	}
	if err := engine.setTabViewport(ctx, tab.session, engine.width, engine.height); err != nil {
		return err
	}
	if err := engine.control.request(ctx, "", "Target.activateTarget", map[string]string{"targetId": tab.target}, nil); err != nil {
		return err
	}
	engine.useTab(tab)
	return nil
}

func (engine *chromiumEngine) closeTab(ctx context.Context, index int) error {
	if len(engine.tabs) == 1 {
		return errTabLast
	}
	tab := engine.tabs[index]
	wasActive := tab.id == engine.activeTab
	if wasActive {
		next := 0
		if index == 0 {
			next = 1
		}
		if err := engine.selectTab(ctx, engine.tabs[next]); err != nil {
			return err
		}
	}

	err := engine.closeTabTarget(ctx, tab.target)
	if err != nil {
		restore, stop := context.WithTimeout(context.WithoutCancel(ctx), chromiumCleanupTimeout)
		defer stop()

		live, inspectErr := engine.tabTargetExists(restore, tab.target)
		if inspectErr != nil {
			return errors.Join(err, inspectErr, engine.Close())
		}
		if live {
			if wasActive {
				return errors.Join(err, engine.selectTab(restore, tab))
			}
			return err
		}
	}

	engine.tabs = slices.Delete(engine.tabs, index, index+1)
	return err
}

func (engine *chromiumEngine) tabTargetExists(ctx context.Context, target string) (bool, error) {
	var result struct {
		Info struct {
			ID string `json:"targetId"`
		} `json:"targetInfo"`
	}
	params := map[string]string{"targetId": target}
	err := engine.control.request(ctx, "", "Target.getTargetInfo", params, &result)
	var failure *engineCDPError
	if errors.As(err, &failure) && failure.Code == -32602 && failure.Message == "No target with given id found" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if result.Info.ID != target {
		return false, errors.New("Chromium returned a different tab identity")
	}
	return true, nil
}

func (engine *chromiumEngine) closeTabTarget(ctx context.Context, target string) error {
	var result struct {
		Success bool `json:"success"`
	}
	if err := engine.control.request(ctx, "", "Target.closeTarget", map[string]string{"targetId": target}, &result); err != nil {
		return err
	}
	if !result.Success {
		return errors.New("could not close the Chromium tab")
	}
	return nil
}
