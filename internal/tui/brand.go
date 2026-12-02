package tui

import lg "charm.land/lipgloss/v2"

const largeDeveloper = `                              ⠰⠶⠶⠶⠶⠶⠶⠶⠶⠶⣦⡀
                         ⠶⠶⠶⠶⠶⠆         ⠸⠷⢆⣀
                     ⣀⣀⠶⠿      ⠠⡦⠠⡦⠠⡆     ⠘⠿⠶⠶⠶⣆⡀
                   ⠴⠶⠉⠉              ⣄⡀        ⠹⢇⣀⡀
                 ⣤⣿     ⢀⣀⣀⣀⣀⣀⣀⣀⣀⣀⡀  ⠘⠓⢤⡄   ⢠⣤⡄ ⠈⢹⡇
               ⣠⠾⠇   ⣀⣀⣠⡌⠉⠉⠉⠉⠉⠉⠉⠉⠉⢡⣄⣀⡀ ⠼⠇   ⠸⢇⡀ ⢀⡼⠇
               ⠿ ⢀⣀⣀⡀⠉⠉⠉⠁   ⠶ ⠶ ⠶ ⠈⠉⠉⠹⠷⠆⣀⡀   ⠈⠛⠛⠛⠁
            ⢀⡰⠶⠶⠶⠋⠉⠉⠉                   ⠹⣇
            ⢸⡇       ⠰⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠆     ⠙⣷
⢠⡜⠛⠛⠛⠛⠛⠛⠻⣤⣤⣤⡌⠁  ⢀⣠⡟⠛⠛⠛  ⣴⠗     ⢀⣴⠗ ⠘⠛⠛⢻⣄⡀ ⠉ ⣤⣤⣤⣼⠛⠛⠛⠛⠛⠛⠛⣤
⠸⠇⣤⡄        ⠻⠿⣤ ⠸⠇⣀⣀⣀⣀⣀⣺⣋⣀     ⢺⣋⣀⣀⣀⣀⣀⣀⡹⠇⢠⡾⠿⠁       ⢠⣤⡤⠿
  ⠘⠇⣤⡄         ⣶ ⣶⠉⠉⠉⠉⠉⠉⠉⠉⣶⣀⣀⡀⢰⣾⠉⠉⠉⠉⠉⠉⠉⣵⡆⢰⡆        ⣤⡜⠟
     ⢹⡇    ⢰⣶⡄ ⠛ ⣿ ⢀⣴⠶⠶⣦⡀ ⣿⠛⠛⠛⢻⣿ ⣠⡶⠶⢶⣄ ⣿⡇⠘⠃ ⣶⡶    ⣿⠁
     ⠘⠃⣤⣀   ⠉⠹⠷⠶ ⣿ ⠈⠁  ⠈⠁ ⣿⣀⣀⣀⣸⣿ ⠉   ⠉ ⣿⡇⠰⠶⠿⠉   ⣀⡤⠛
       ⠉⠉⢲⡆  ⢀⣀⣤ ⠉⠶⠶⠶⠶⠶⠶⠶⠶⠙⠟⠿⠟⠏⠹⠶⠶⠶⠶⠶⠶⠶⠏⠁⢠⣄⣀  ⢰⡞⠉⠁
         ⠈⠁⠶⠶⠈⠉⠁⣤    ⢰⣆⣰⡆        ⣶⣀⣶    ⢠⣼⠋⠉⠶⠶⠈⠁
                ⠛⠛⣤   ⠻⠟         ⠘⣿⠃  ⢠⡜⠛⠃
            ⢀⢠⣤⣤⣤ ⠛⠛⢶⣶⣀⣠⣤⣤⣤⣤⣤⣤⣤⣤⣤⣤⣀⣠⣤⠞⠛⠁⣤⣤⣤⡄
            ⢸⡇       ⠈⠛⠋         ⠈⠛⠋      ⠸⣿⣀
          ⢀⣴⡄   ⢠⡿⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠛⠻⢷⡄   ⠛⢀⡀
         ⢠⡼⠃    ⠘⡃           ⢠⡄        ⣚⠃    ⠘⢧⡄
       ⣀⣤⣿ ⠶⠐⠶⠐⠖ ⣿     ⢀⣴⠟  ⢠⡿⠁⠻⣦⣄    ⢀⣿ ⠶ ⠶⠐⠶ ⣿⣤⣀
       ⣿    ⢀⣀⣀⣀⣀⢻⡇    ⠻⣧⡀ ⢠⣿⠁ ⢀⣼⡿⠃   ⢸⡏⢀⣀⣀⣀     ⣿
       ⠉⢶⡆ ⣤⡾⠋⠉⠉⢛⡈⢱⡆    ⠈⠛⢀⣿⠃  ⠛⠁    ⢰⡎⢡⡟⠉⠉⠙⢷⡄ ⢰⡶⠉
        ⠸⢇⣀⡿⣇ ⢴⡄⢸⡇⠸⠇                 ⠼⠇⣼⡇⢠⡆ ⣸⠇⣀⣸⠇
         ⠈⠉⠁⠈⣷⠈⠁⠈⠁ ⠿⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⣶⡶⠶⠶⠶⠶⠿ ⠙⠁⠈⠁⣾⠁ ⠉⠉
             ⠿⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠿`

const largeWordmark = `  ⣠⣤⣤⣤⣤⡀                ⢠⣤⣤⡄    ⣴⣦
 ⢸⣿⠁ ⠈⠿⠇ ⣠⣶⣶⣶⣶⣄ ⣶⣶⣶⣶⣶⣶⣆   ⣿⡇   ⢶⣾⣷  ⠰⣶⣶⡶⢶⣶⡄
 ⢸⣿ ⠛⠛⣿⡇ ⣿⣇  ⣿⣿ ⢸⣿⠈⣿⡇⢸⣿   ⣿⡇    ⣿⣿   ⣿⣿  ⣿⡇
 ⠈⠻⠿⠿⠿⠟⠁ ⠙⠿⠿⠿⠟⠃ ⠿⠿⠚⠿⠇⠸⠿⠇⠸⠿⠿⠿⠿⠆⠰⠿⠿⠿⠿⠇⠸⠿⠿⠇⠺⠿⠿`

const developerMark = `                  ⣀⣀⣀⡐⠶⠶⠶⠶⠶⠶⠶⣄⡀
               ⣀⣠⣤⠉⠉⠉⠉⢀⡀⣀⢠⡀  ⠉⢱⣦⣤⣤
             ⡰⠶⠉⠁         ⢠⡄     ⠈⢧⣤
           ⣠⡞⠃   ⡰⠶⠶⠶⠶⠶⠶⢦  ⠉⣿   ⡟⠂ ⣿
          ⠰⠏⣀⣀⣀⠉⠉⠁  ⠤⠠⠤⠆⠈⠉⠹⠦⢄⡀  ⠙⠓⠚⠃
        ⢀⡜⠛⠛⠋⠉⠉⢀⣀⣀⣀⣀⣀⣀⣀⣀⣀⡀  ⠈⢻⡄
⢀⠶⠶⠶⠶⠶⣆⣀⣈⠃  ⣠⠶⠶⠎⠉⣩⠍⠉⠉⠉⢉⣽⠉⠳⠶⢶⣀ ⠃⢀⣀⣠⠶⠶⠶⠶⠶⣀
⠘⠲⡆     ⠘⠛⠦⠘⢃⣤⣤⣤⣼⣯⡄   ⢺⣥⣤⣤⣤⣤⡛⠰⠞⠃     ⢰⡶⠛
  ⠁⠻⣤   ⣠⡀⠸⠇⣿ ⣠⣤⣄⡀⢸⠷⠶⠶⣿⢀⣠⣤⣄ ⣿⠸⠇⢀⣄  ⢠⡾⠋⠁
    ⠛⣤⡀ ⠈⠹⠶⠆⣿ ⠉ ⠈⠁⢸⣄⣤⣄⣿⠈⠁ ⠉ ⣿⠰⠶⠟⠁ ⣠⡜⠃
      ⠹⠇⣤⡰⠶⠆ ⠛⠛⣛⢛⡛⠃⠉⠛⠉⠈⢛⡛⣛⠛⠛⠁⢰⡶⢤⣄⠿⠁
           ⠸⠷⣄ ⠘⡿⠃     ⠈⢿⠇ ⣠⠶⠟
        ⢀⡔⠖⠒⠂⠉⠓⢶⣤⠶⠶⠶⠶⠶⠶⠶⣤⡶⠚⠉⠰⠶⢶⡀
       ⢀⣬⠃ ⢀⣴⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⠶⣄ ⠘⠳⢄
      ⢠⠞⡁ ⢀⠘⣃     ⡀ ⢀⣴⣀     ⡛⢀  ⡘⢦⡀
     ⣶⠛⠈⠁⠉⠈⠁⢿   ⢴⣟⠁ ⣾⠃⠈⣳⡄  ⢸⡇⠈⠈⠁⠉⠘⠛⣦
     ⠋⣦ ⣴⠟⠛⢛⡘⣧   ⠙⠃⣼⠃ ⠚⠉  ⢠⡞⣵⠛⠛⠳⡄ ⣶⠋
      ⠻⠤⠻⣄⠿⠸⡇⢛⣄⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣸⠃⡿⠰⢇⡴⠣⠤⠟
         ⠿⠤⠤⠤⠬⠭⠭⠭⠭⠭⠭⠭⠭⠭⠭⠭⠭⠭⠤⠤⠤⠼⠇`

const wordmark = ` ⣠⡶⠶⣶⡄  ⣀   ⡀⣀⢀⡀ ⠰⢶⣶   ⣶⡆ ⢀⣀⢀⣀
 ⣿ ⣤⣭⡅⢰⣿⠛⢻⡇⢘⣿⢻⡟⢻⡇ ⢸⣿  ⠙⣿⡇ ⠘⣿⠛⢻⡇
 ⠻⠷⠶⠿⠃⠘⠿⠶⠾⠃⠰⠿⠸⠇⠸⠷⠰⠾⠿⠶ ⠶⠿⠷⠆⠰⠿⠆⠾⠷`

// compactMark is the 20-column version of the same mascot.
const compactMark = `       ⢀⣀⠶⠦⠛⣛⠛⠳⣄⣀
     ⢀⡴⠋⢀⣤⣤⣤⡀⠲⡄ ⡄⢳
    ⢠⠬⠶⠎⣁⣀⣂⣂⡈⠑⢢⡀⠉⠉
⠼⡛⠛⠒⠮⡠⢞⣋⣽⡉⠉⣝⣉⣛⠆⠥⠒⠛⢛⡷
 ⠈⢆ ⠢⡍⡇⠖⠂⣟⣛⡇⠒⠆⡏⡥⠂⣰⠏
   ⠉⠒⠣⣌⠹⡭⠉⠉⠈⡽⢉⡴⠓⠚
    ⡰⠉⣨⣽⣾⣿⣿⣿⣾⣭⡘⠧⡀
  ⢠⠎⠠⠈⡇ ⣠ ⡴⢢⡀⢠⡅ ⠵⢄
  ⠈⢆⢎⡭⡽⣀⣈⣙⣁⣉⣀⡾⡏⣍⢆⠏
    ⠘⠒⠒⠛⠛⠛⠛⠛⠛⠓⠒⠋`

func (t Theme) splashLogo(width, height int) string {
	mascot := lg.NewStyle().Foreground(t.accent)
	title := lg.NewStyle().Foreground(t.primary).Bold(true)
	original := [][2]string{{largeDeveloper, largeWordmark}, {developerMark, wordmark}}
	for _, art := range original {
		stack := lg.JoinVertical(lg.Center, mascot.Render(art[0]), title.Render(art[1]))
		if lg.Width(stack) <= width && lg.Height(stack) <= height {
			return stack
		}
	}
	// Preserve the original detail when a short terminal only fits the
	// wordmark beside the mascot.
	for _, art := range original {
		if lg.Height(art[0]) <= height && lg.Width(art[0])+lg.Width(art[1])+3 <= width {
			return lg.JoinHorizontal(lg.Center, mascot.Render(art[0]), "   ", title.Render(art[1]))
		}
	}
	compact := lg.JoinVertical(lg.Center, mascot.Render(compactMark), title.Render(wordmark))
	if lg.Width(compact) <= width && lg.Height(compact) <= height {
		return compact
	}
	for _, fallback := range []string{mascot.Render(compactMark), title.Render(wordmark)} {
		if lg.Width(fallback) <= width && lg.Height(fallback) <= height {
			return fallback
		}
	}
	return t.highlight().Render(fit("Gomlin", width))
}
