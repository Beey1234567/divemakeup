//go:build qa_visible_for_blackbox

package ui

import "github.com/egoist/mygo"

// qaVisibleForBlackbox is ONLY enabled in ephemeral, non-shippable QA builds used by external
// black-box vision frameworks (such as Midscene.js) that must physically observe Dive Makeup
// windows via desktop screenshots. Packaging or shipping this tag is strictly forbidden by
// scripts/check_gates.sh and all release packaging scripts.
const qaVisibleForBlackbox = true

func applyNormalWindowProtection(_ *mygo.Window, _ bool, _ bool) {}

func applyOverlayWindowProtection(_ *mygo.Window, _ bool) {}
