package com.fastcat.platform.fastcat

internal data class RouteCountry(val flag: String, val phrases: List<String>, val codes: List<String>)

private val regionalPair = Regex("[\\x{1F1E6}-\\x{1F1FF}]{2}")
private val locationTokens = Regex("[A-Z0-9]+")
private val taiwan = Regex("TWN?\\d*")

internal fun routeFlag(name: String, countries: List<RouteCountry>): String {
    regionalPair.find(name)?.let { return it.value }
    val normalized = name.uppercase().replace("臺灣", "台灣")
    val tokens = locationTokens.findAll(normalized).map { it.value }.toSet()
    if (tokens.any(taiwan::matches)) return "🇹🇼"
    return countries.firstOrNull { it.phrases.any(normalized::contains) || it.codes.any(tokens::contains) }
        ?.flag ?: "🌐"
}

internal fun autoTargets(all: List<String>, excluded: Set<String>, current: String): List<String> =
    if (current.isNotEmpty() && current in all) listOf(current) else all.filterNot(excluded::contains)
