
# DataDack's own look for the list bash shows after the second Tab. A suggestion
# is "value<TAB>text", or "value<TAB>heading<TAB>text" when DATADACK_TAB is set.
__ddc_format_comp_descriptions()
{
    local tab=$'\t' longest=$1 indent="" listing="" heading comp desc room i
    local -a lines=() headings=()

    if [[ $(type -t compopt) == builtin ]]; then
        compopt -o nosort 2>/dev/null
    fi

    # COMP_TYPE 63 only lists. Anything else may put the entries on the command
    # line, so headings and spaces in front would end up there. Once a name is
    # half typed the list is short and needs no headings.
    if [[ ${COMP_TYPE-} == 63 ]]; then
        listing=1
        if [[ -z ${cur//-/} ]]; then
            indent="  "
        fi
    fi

    # The headings in the order they come, the global options last.
    local seen="$tab" last=""
    for i in "${!COMPREPLY[@]}"; do
        heading=""
        if [[ ${COMPREPLY[i]} == *$tab*$tab* ]]; then
            heading=${COMPREPLY[i]#*$tab}
            heading=${heading%%$tab*}
        fi
        if [[ $seen != *"$tab$heading$tab"* ]]; then
            seen+="$heading$tab"
            if [[ $heading == GLOBAL* ]]; then
                last=$heading
            else
                headings+=("$heading")
            fi
        fi
    done
    if [[ -n $last ]]; then
        headings+=("$last")
    fi
    if [[ ${#headings[@]} -eq 1 && -z ${headings[0]} ]]; then
        indent=""
    fi

    local h
    for h in "${headings[@]}"; do
        if [[ -n $indent && -n $h ]]; then
            if ((${#lines[@]} > 0)); then
                lines+=(" ")
            fi
            lines+=("$h")
        fi
        for i in "${!COMPREPLY[@]}"; do
            comp=${COMPREPLY[i]%%$tab*}
            desc="" heading=""
            if [[ ${COMPREPLY[i]} == *$tab* ]]; then
                desc=${COMPREPLY[i]#*$tab}
            fi
            if [[ $desc == *$tab* ]]; then
                heading=${desc%%$tab*}
                desc=${desc#*$tab}
            fi
            if [[ $heading != "$h" ]]; then
                continue
            fi
            room=$((${COLUMNS:-80} - ${#indent} - longest - 3))
            if [[ -n $desc ]] && ((room > 12)); then
                if ((${#desc} > room)); then
                    desc="${desc:0:room-1}…"
                fi
                printf -v comp "%-${longest}s  %s" "$comp" "$desc"
            fi
            lines+=("$indent$comp")
        done
    done

    # One entry per line: bash makes columns when two would fit beside each other.
    if [[ -n $listing && ${#lines[@]} -gt 0 && "${COMPREPLY[*]}" == *$tab* ]]; then
        printf -v "lines[0]" "%-$((${COLUMNS:-80} / 2 + 1))s" "${lines[0]}"
    fi
    COMPREPLY=("${lines[@]}")
}

__ddc_tab()
{
    local -x DATADACK_TAB=bash
    __start_ddc "$@"
}

# datadack is the old name.
if [[ $(type -t compopt) == builtin ]]; then
    complete -o default -F __ddc_tab ddc datadack
else
    complete -o default -o nospace -F __ddc_tab ddc datadack
fi
