if(NOT DEFINED PEERPOLIS_BIN OR "${PEERPOLIS_BIN}" STREQUAL "")
    message(FATAL_ERROR "PEERPOLIS_BIN must be set")
endif()
if(NOT DEFINED EXPECTED_VERSION OR "${EXPECTED_VERSION}" STREQUAL "")
    message(FATAL_ERROR "EXPECTED_VERSION must be set")
endif()

execute_process(
    COMMAND "${PEERPOLIS_BIN}" --version
    RESULT_VARIABLE exit_code
    OUTPUT_VARIABLE stdout_raw
    ERROR_VARIABLE stderr_raw
)

if(NOT exit_code EQUAL 0)
    message(FATAL_ERROR "peerpolis-music --version exited with ${exit_code}; stderr='${stderr_raw}'")
endif()

string(STRIP "${stdout_raw}" stdout_trimmed)
set(expected_line "peerpolis-music ${EXPECTED_VERSION}")
if(NOT "${stdout_trimmed}" STREQUAL "${expected_line}")
    message(FATAL_ERROR "peerpolis-music --version printed '${stdout_trimmed}', want '${expected_line}'")
endif()
