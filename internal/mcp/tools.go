package mcp

// toolSchemas describes the tools to MCP clients. The text is what a model
// reads to choose and call a tool, so keep it exact: say what the tool does,
// when another tool fits better, and what it returns or refuses.
func toolSchemas() []map[string]any {
	return []map[string]any{
		{
			"name":  "desktop_snapshot",
			"title": "Take a desktop screenshot",
			"description": "Capture the whole desktop as a JPEG, together with the active window, the screen size, the cursor position and the controls of the foreground window. " +
				"Use it to see the screen before acting and to check the result afterwards. " +
				"When you only need control names and positions, use desktop_elements, which sends no image. " +
				"Returns a JSON text part and an image part. All positions use a 0 to 1000 grid over the full screen, with 0,0 at the top left; only the cursor position is in pixels. " +
				"The values of password fields are removed from the JSON by default, but the image shows everything visible on the screen. " +
				"Set zoom to also get one part of the screen in full detail, as a second image without loss: when text or icons are too small to read, or to check colors, borders and spacing. Set grid to place a click where there is no control, such as on a canvas.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"zoom": map[string]any{
						"type":        "string",
						"description": "Optional. Two opposite corners of the part to show in detail, X1,Y1 X2,Y2 on the 0 to 1000 grid. Positions in later calls stay those of the whole screen.",
						"examples":    []string{"0,0 300,200"},
					},
					"grid": map[string]any{
						"type":        "boolean",
						"description": "Optional. Draw a thin line at every 100 of the 0 to 1000 grid on the first image. Off by default, so the picture shows the screen as it is.",
						"examples":    []string{},
					},
				},
				"additionalProperties": false,
			},
			"annotations": annotations(true, false, true, false),
		},
		{
			"name":  "desktop_elements",
			"title": "List controls in the active window",
			"description": "List the buttons, inputs, links and other controls of the foreground window, without a screenshot. " +
				"Use it to get the id for click_element in desktop_act, or an exact position to click or annotate. " +
				"Use desktop_snapshot instead when you need to see the screen, or when this list is empty: some apps do not expose their controls. " +
				"Returns a JSON array of controls with id, role, label, value, and the center and size on the 0 to 1000 grid. Password values are removed by default. " +
				"desktop_act finds the same control again by its role and label if the window changed, and refuses when it is gone, so list the controls again after a change.",
			"inputSchema": noInput(),
			"annotations": annotations(true, false, true, false),
		},
		{
			"name":  "desktop_windows",
			"title": "List windows and pick yours",
			"description": "List the open app windows, from front to back, or pick the one you work in. Windows only for now. " +
				"You share the computer with the user: you work in one window, and the user can go on in any other one at the same time. " +
				"Your window is the one you opened with desktop_act, clicked in first, or picked here. While the user is in another window, snapshots show only yours, and your clicks and text still go to it. " +
				"Use it when desktop_act says that you have no window or that yours was closed, or to change to another app. Do not pick a window the user is working in unless they asked for it. " +
				"Returns a JSON array with id, title, app, and in_front, yours and minimized when true.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"use": map[string]any{
						"type":        "integer",
						"description": "Optional. The id of the window to work in from now on.",
						"examples":    []string{},
					},
				},
				"additionalProperties": false,
			},
			"annotations": annotations(true, false, true, false),
		},
		{
			"name":  "desktop_act",
			"title": "Click, type and open on the desktop",
			"description": "Send mouse and keyboard input to the real desktop, or open an app or web page, by running commands in order. " +
				"Use it for steps you have already worked out from desktop_snapshot or desktop_elements. " +
				"Use desktop_task to hand over a whole goal, and desktop_annotate to show the user something without clicking. " +
				"Each command passes Actilo's safety check first. One that is blocked, or that would need the user's approval (for example send, pay or delete), is refused, because this tool cannot ask. " +
				"The user can keep working in other windows meanwhile: you control only your own (see desktop_windows). Open an app or a url first to get one. " +
				"A url opens in a browser of your own, where the user is not signed in. For a page that needs their account, ask them, or pick their browser window with desktop_windows. " +
				"Buttons and links are pressed without the mouse when the user is elsewhere. Typing, keys and scrolling wait for a short pause of the user, so send every step you are sure of in one call: ten steps together take about as long as two alone. " +
				"The batch stops at the first refusal or error, and commands before it have already run. " +
				"In dry-run mode nothing is sent and the reply lists what would run; in guide mode input is refused. " +
				"Returns the commands that ran. Take a new snapshot to confirm the effect.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"commands": map[string]any{
						"type": "string",
						"description": "One command per line, run in order. X,Y is a position on the 0 to 1000 grid. Commands: " +
							"click X,Y; doubleclick X,Y; rightclick X,Y; click_element ID; move X,Y; drag X1,Y1 X2,Y2 (more points draw one stroke through all of them, to draw a curve or sign); " +
							"scroll up|down|left|right COUNT X,Y (count and position optional); type TEXT; press KEYS COUNT (count optional, for example press ctrl+s); " +
							"open APP; url ADDRESS; wait MILLISECONDS (60000 at most).",
						"examples": []string{"click_element 4\ntype Hello\npress Return", "open calculator\nwait 800"},
					},
				},
				"required":             []string{"commands"},
				"additionalProperties": false,
			},
			"annotations": annotations(false, true, false, true),
		},
		{
			"name":  "desktop_annotate",
			"title": "Draw a guide on the screen",
			"description": "Draw one mark on top of the desktop, or clear marks, to show the user where something is. Windows only for now: on Linux and macOS drawing returns an error. " +
				"It never clicks, types or changes an app. Use desktop_act when the step should be done for the user. " +
				"A mark stays until it is cleared; drawing again with the same id replaces it, and drawing without an id adds another one. " +
				"It also draws in guide and dry-run mode. Returns the command that was drawn.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type": "string",
						"description": "One drawing command, with positions on the 0 to 1000 grid. COLOR, id NAME and the text of a point, rect or arrow are optional: " +
							"point X,Y COLOR id NAME : TEXT; rect X1,Y1 X2,Y2 COLOR id NAME : TEXT; arrow X1,Y1 X2,Y2 COLOR id NAME : TEXT; " +
							"circle X,Y,RADIUS COLOR id NAME; label X,Y COLOR : TEXT (no id); clear NAME (or clear alone to remove every mark).",
						"examples": []string{"point 250,400 #38bdf8 id step1 : Click here", "clear step1"},
					},
				},
				"required":             []string{"command"},
				"additionalProperties": false,
			},
			"annotations": annotations(false, false, false, false),
		},
		{
			"name":  "desktop_task",
			"title": "Give Actilo a whole task",
			"description": "Hand a goal in plain language to Actilo's own agent, which looks at the screen, plans and acts step by step until it finishes or reaches its step or time limit. " +
				"Use it for tasks with several steps that you do not want to drive yourself. Use desktop_act for steps you already know, because it is faster and needs no model. " +
				"It needs a model set up in Actilo, and screenshots go to that model's provider unless the model is local. " +
				"The call returns only when the task ends, which can take minutes. " +
				"Steps pass the same safety check as desktop_act. A step that needs approval is refused, because this server has no approval prompt. " +
				"In dry-run mode no input is sent. Returns JSON with the final state, a summary, the number of actions and the events.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal": map[string]any{
						"type":        "string",
						"description": "The result you want, in any language. Name the app, file or page, and say when the task is done.",
						"examples":    []string{"Open Calculator, work out 18 percent of 2450 and tell me the result"},
					},
				},
				"required":             []string{"goal"},
				"additionalProperties": false,
			},
			"annotations": annotations(false, true, false, true),
		},
	}
}

func noInput() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

// annotations are the MCP behaviour hints. Clients use them to decide what to
// ask the user about, so they must match what the tool can really do.
func annotations(readOnly, destructive, idempotent, openWorld bool) map[string]any {
	return map[string]any{
		"readOnlyHint":    readOnly,
		"destructiveHint": destructive,
		"idempotentHint":  idempotent,
		"openWorldHint":   openWorld,
	}
}
