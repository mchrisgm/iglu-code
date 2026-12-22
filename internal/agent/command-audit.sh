# Written by iglu-agent because command audit is on for this igloo.
# It sends each command typed in a terminal to the agent, which hides secrets
# in it and reports it to Iglu.
case $- in *i*) ;; *) return 0 ;; esac
[ -z "$__iglu_tty" ] || return 0
__iglu_tty=$(tty 2>/dev/null)
__iglu_dir=$PWD
__iglu_send() { # exit code, start, folder, line
  local dir=$3 line=${4:0:16000}
  dir=${dir//\\/\\\\} dir=${dir//$'\t'/\\t} dir=${dir//$'\n'/\\n}
  line=${line//\\/\\\\} line=${line//$'\t'/\\t} line=${line//$'\n'/\\n}
  /usr/bin/logger -d --socket-errors=off -S 64k -u /run/iglu/commands.sock -t iglu-command -- "$2"$'\t'"$1"$'\t'"$__iglu_tty"$'\t'"$dir"$'\t'"$line" 2>/dev/null
}
if [ -n "$BASH_VERSION" ]; then
  __iglu_prompt() {
    local code=$? entry n at line
    entry=$(HISTTIMEFORMAT='%s ' builtin history 1)
    # Lines that start with a space, or repeat the last, count too. They are
    # taken out of the history again, as HISTCONTROL asked.
    [ -z "$HISTCONTROL" ] || { __iglu_keep=$HISTCONTROL; HISTCONTROL=; }
    [[ $entry =~ ^[[:space:]]*([0-9]+)[*]?[[:space:]]+([0-9]+)[[:space:]](.*)$ ]] || { __iglu_n=0 __iglu_dir=$PWD; return $code; } # an empty history
    n=${BASH_REMATCH[1]} at=${BASH_REMATCH[2]}
    line=${entry#*"${BASH_REMATCH[2]} "}
    if [ -n "$__iglu_n" ] && [ "$n" != "$__iglu_n" ]; then
      __iglu_send "$code" "$at" "$__iglu_dir" "$line"
      case $__iglu_keep:$line in
        *ignorespace*:\ *|*ignoreboth*:\ *) builtin history -d "$n"; n=$((n - 1)) ;;
        *) if [[ $__iglu_keep == *ignoredups* || $__iglu_keep == *ignoreboth* ]] && [ "$line" = "$__iglu_line" ]; then builtin history -d "$n"; n=$((n - 1)); fi; __iglu_line=$line ;;
      esac
    fi
    __iglu_n=$n __iglu_dir=$PWD
    return $code
  }
  PROMPT_COMMAND[1]=__iglu_prompt # [0] is what ~/.bashrc sets
  trap __iglu_prompt EXIT # a line that ends the shell gets no prompt after it
elif [ -n "$ZSH_VERSION" ]; then
  zmodload zsh/datetime
  __iglu_preexec() { __iglu_line=$1 __iglu_at=$EPOCHSECONDS __iglu_dir=$PWD; }
  __iglu_precmd() {
    local code=${1:-$?}
    [ -z "$__iglu_line" ] || __iglu_send "$code" "$__iglu_at" "$__iglu_dir" "$__iglu_line"
    __iglu_line=
    return $code
  }
  __iglu_exit() { local code=$?; (( ZSH_SUBSHELL )) || __iglu_precmd $code; } # a line that ends the shell gets no prompt after it
  preexec_functions+=(__iglu_preexec) precmd_functions=(__iglu_precmd $precmd_functions) zshexit_functions+=(__iglu_exit)
fi
echo 'Commands typed in this terminal are recorded.'
